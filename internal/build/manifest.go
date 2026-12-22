package build

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

const androidNS = "http://schemas.android.com/apk/res/android"

// attributeNames maps the resource IDs of framework attributes to their
// names. The platform reads a manifest by ID, and tools that shrink an APK
// may drop the names. The IDs are from the platform's public-final.xml.
var attributeNames = map[uint32]string{
	0x01010003: "name",
	0x0101000f: "debuggable",
	0x0101020c: "minSdkVersion",
	0x0101021b: "versionCode",
	0x0101021c: "versionName",
	0x01010270: "targetSdkVersion",
	0x01010271: "maxSdkVersion",
	0x01010272: "testOnly",
	0x0101028e: "required",
	0x01010576: "versionCodeMajor",
}

// attribute is a manifest value. A build can also store a reference to a
// resource, which this package does not follow: number and boolean are
// then nil and text names the reference.
type attribute struct {
	text    string
	number  *int64
	boolean *bool
}

func numberAttribute(n int64) attribute {
	return attribute{text: strconv.FormatInt(n, 10), number: &n}
}

func boolAttribute(b bool) attribute {
	return attribute{text: strconv.FormatBool(b), boolean: &b}
}

// textAttribute reads a value stored as text, which may still be a number
// or a boolean.
func textAttribute(s string) attribute {
	switch s {
	case "true", "false":
		return boolAttribute(s == "true")
	}
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		return attribute{text: s, number: &n}
	}
	return attribute{text: s}
}

// element is one manifest element. Attributes of the Android namespace are
// keyed as "android:name".
type element struct {
	name  string
	attrs map[string]attribute
}

func (e element) set(namespace, name string, id uint32, value attribute) {
	if known, ok := attributeNames[id]; ok {
		name = "android:" + known
	} else if namespace == androidNS {
		name = "android:" + name
	}
	e.attrs[name] = value
}

// manifest holds the root element and its direct children. Nothing this
// package reports is stored deeper.
type manifest struct {
	root     element
	children []element
}

// child returns the first direct child with a name, or an empty element.
func (m manifest) child(name string) element {
	for _, c := range m.children {
		if c.name == name {
			return c
		}
	}
	return element{}
}

var errTruncated = errors.New("the data ends too early")

// protoFields calls fn for every field of a protocol buffer message.
// number is set for varint fields, data for length-delimited ones.
func protoFields(b []byte, fn func(field int, number uint64, data []byte) error) error {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 || tag>>3 == 0 || tag>>3 > math.MaxInt32 {
			return errTruncated
		}
		b = b[n:]
		var number uint64
		var data []byte
		switch tag & 7 {
		case 0:
			number, n = binary.Uvarint(b)
			if n <= 0 {
				return errTruncated
			}
		case 1:
			n = 8
		case 2:
			size, header := binary.Uvarint(b)
			if header <= 0 || size > uint64(len(b)-header) {
				return errTruncated
			}
			n = header + int(size)
			data = b[header:n:n]
		case 5:
			n = 4
		default:
			return fmt.Errorf("unknown wire type %d", tag&7)
		}
		if n > len(b) {
			return errTruncated
		}
		b = b[n:]
		if err := fn(int(tag>>3), number, data); err != nil {
			return err
		}
	}
	return nil
}

// parseProtoManifest reads the manifest of an app bundle, an XmlNode of
// aapt2's Resources.proto.
func parseProtoManifest(b []byte) (manifest, error) {
	root, children, err := protoNode(b)
	if err != nil {
		return manifest{}, err
	}
	m := manifest{root: root}
	for _, raw := range children {
		child, _, err := protoNode(raw)
		if err != nil {
			return manifest{}, err
		}
		if child.name != "" {
			m.children = append(m.children, child)
		}
	}
	return m, nil
}

// protoNode reads an XmlNode. Text nodes give an element without a name.
// The children are returned undecoded, so nesting cannot exhaust the stack.
func protoNode(b []byte) (element, [][]byte, error) {
	e := element{attrs: map[string]attribute{}}
	var children [][]byte
	err := protoFields(b, func(field int, _ uint64, node []byte) error {
		if field != 1 { // element
			return nil
		}
		return protoFields(node, func(field int, _ uint64, data []byte) error {
			switch field {
			case 3: // name
				e.name = string(data)
			case 4: // attribute
				return protoAttribute(data, e)
			case 5: // child
				children = append(children, data)
			}
			return nil
		})
	})
	return e, children, err
}

func protoAttribute(b []byte, e element) error {
	var namespace, name string
	var id uint32
	var value attribute
	var compiled *attribute
	err := protoFields(b, func(field int, number uint64, data []byte) error {
		switch field {
		case 1:
			namespace = string(data)
		case 2:
			name = string(data)
		case 3:
			value = textAttribute(string(data))
		case 5:
			id = uint32(number)
		case 6:
			var err error
			compiled, err = protoItem(data)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if compiled != nil {
		if compiled.text == "" {
			compiled.text = value.text
		}
		value = *compiled
	}
	e.set(namespace, name, id, value)
	return nil
}

// protoItem reads a compiled value. It returns nil for the kinds of value
// that say no more than the attribute's text does.
func protoItem(b []byte) (*attribute, error) {
	var value *attribute
	set := func(a attribute) { value = &a }
	err := protoFields(b, func(field int, _ uint64, data []byte) error {
		switch field {
		case 1: // reference: keep the text, such as "@string/version"
			set(attribute{})
		case 2, 3: // string, raw string
			return protoFields(data, func(field int, _ uint64, data []byte) error {
				if field == 1 {
					set(attribute{text: string(data)})
				}
				return nil
			})
		case 7: // primitive
			return protoFields(data, func(field int, number uint64, _ []byte) error {
				switch field {
				case 6:
					set(numberAttribute(int64(int32(number))))
				case 7:
					set(numberAttribute(int64(uint32(number))))
				case 8:
					set(boolAttribute(number != 0))
				}
				return nil
			})
		}
		return nil
	})
	return value, err
}

// Chunk and value types of the binary XML in an APK, from the platform's
// ResourceTypes.h.
const (
	chunkStringPool   = 0x0001
	chunkXML          = 0x0003
	chunkStartElement = 0x0102
	chunkEndElement   = 0x0103
	chunkResourceMap  = 0x0180

	stringPoolUTF8 = 1 << 8

	valueReference        = 0x01
	valueString           = 0x03
	valueDynamicReference = 0x07
	valueIntDec           = 0x10
	valueIntHex           = 0x11
	valueIntBoolean       = 0x12
)

type chunk struct {
	kind   uint16
	header []byte
	body   []byte
	all    []byte
}

// nextChunk splits the first chunk off b.
func nextChunk(b []byte) (chunk, []byte, error) {
	if len(b) < 8 {
		return chunk{}, nil, errTruncated
	}
	header := int(binary.LittleEndian.Uint16(b[2:]))
	size := binary.LittleEndian.Uint32(b[4:])
	if header < 8 || uint64(size) < uint64(header) || uint64(size) > uint64(len(b)) {
		return chunk{}, nil, errTruncated
	}
	return chunk{
		kind:   binary.LittleEndian.Uint16(b),
		header: b[:header],
		body:   b[header:size],
		all:    b[:size],
	}, b[size:], nil
}

// parseBinaryManifest reads the manifest of an APK.
func parseBinaryManifest(b []byte) (manifest, error) {
	file, _, err := nextChunk(b)
	if err != nil {
		return manifest{}, err
	}
	if file.kind != chunkXML {
		return manifest{}, errors.New("not Android binary XML")
	}
	var m manifest
	var pool stringPool
	var ids []byte
	depth := 0
	for rest := file.body; len(rest) > 0; {
		var c chunk
		if c, rest, err = nextChunk(rest); err != nil {
			return manifest{}, err
		}
		switch c.kind {
		case chunkStringPool:
			if pool, err = newStringPool(c); err != nil {
				return manifest{}, err
			}
		case chunkResourceMap:
			ids = c.body
		case chunkStartElement:
			depth++
			if depth > 2 {
				continue
			}
			e, err := binaryElement(c.body, pool, ids)
			if err != nil {
				return manifest{}, err
			}
			if depth == 1 {
				m.root = e
			} else {
				m.children = append(m.children, e)
			}
		case chunkEndElement:
			depth--
		}
	}
	return m, nil
}

func binaryElement(b []byte, pool stringPool, ids []byte) (element, error) {
	if len(b) < 20 {
		return element{}, errTruncated
	}
	e := element{name: pool.at(binary.LittleEndian.Uint32(b[4:])), attrs: map[string]attribute{}}
	start := int(binary.LittleEndian.Uint16(b[8:]))
	size := int(binary.LittleEndian.Uint16(b[10:]))
	count := int(binary.LittleEndian.Uint16(b[12:]))
	if count > 0 && (size < 20 || start+size*count > len(b)) {
		return element{}, errTruncated
	}
	for i := range count {
		a := b[start+i*size:]
		name := binary.LittleEndian.Uint32(a[4:])
		var id uint32
		if at := uint64(name) * 4; at+4 <= uint64(len(ids)) {
			id = binary.LittleEndian.Uint32(ids[at:])
		}
		data := binary.LittleEndian.Uint32(a[16:])
		var value attribute
		switch a[15] {
		case valueString:
			value = textAttribute(pool.at(data))
		case valueIntDec:
			value = numberAttribute(int64(int32(data)))
		case valueIntHex:
			value = numberAttribute(int64(data))
		case valueIntBoolean:
			value = boolAttribute(data != 0)
		case valueReference, valueDynamicReference:
			value = attribute{text: fmt.Sprintf("@0x%08x", data)}
		default:
			value = attribute{text: pool.at(binary.LittleEndian.Uint32(a[8:]))}
		}
		e.set(pool.at(binary.LittleEndian.Uint32(a)), pool.at(name), id, value)
	}
	return e, nil
}

type stringPool struct {
	offsets []byte
	data    []byte
	utf8    bool
}

func newStringPool(c chunk) (stringPool, error) {
	if len(c.header) < 28 {
		return stringPool{}, errTruncated
	}
	count := uint64(binary.LittleEndian.Uint32(c.header[8:]))
	start := uint64(binary.LittleEndian.Uint32(c.header[20:]))
	if count*4 > uint64(len(c.body)) || (count > 0 && start > uint64(len(c.all))) {
		return stringPool{}, errTruncated
	}
	if count == 0 {
		return stringPool{}, nil
	}
	return stringPool{
		offsets: c.body[:count*4],
		data:    c.all[start:],
		utf8:    binary.LittleEndian.Uint32(c.header[16:])&stringPoolUTF8 != 0,
	}, nil
}

// at returns a string by index, or "" when there is none: 0xffffffff
// stands for an absent string.
func (p stringPool) at(index uint32) string {
	if uint64(index)*4 >= uint64(len(p.offsets)) {
		return ""
	}
	offset := binary.LittleEndian.Uint32(p.offsets[uint64(index)*4:])
	if uint64(offset) >= uint64(len(p.data)) {
		return ""
	}
	b := p.data[offset:]
	if p.utf8 {
		// The length in UTF-16 units comes first, then the one in bytes.
		_, b = poolLength8(b)
		n, b := poolLength8(b)
		if n > len(b) {
			return ""
		}
		return strings.ToValidUTF8(string(b[:n]), "\uFFFD")
	}
	if len(b) < 2 {
		return ""
	}
	n := int(binary.LittleEndian.Uint16(b))
	b = b[2:]
	if n&0x8000 != 0 {
		if len(b) < 2 {
			return ""
		}
		n = (n&0x7fff)<<16 | int(binary.LittleEndian.Uint16(b))
		b = b[2:]
	}
	if n > len(b)/2 {
		return ""
	}
	units := make([]uint16, n)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return string(utf16.Decode(units))
}

func poolLength8(b []byte) (int, []byte) {
	if len(b) == 0 {
		return 0, nil
	}
	n := int(b[0])
	if n&0x80 == 0 {
		return n, b[1:]
	}
	if len(b) < 2 {
		return 0, nil
	}
	return (n&0x7f)<<8 | int(b[1]), b[2:]
}
