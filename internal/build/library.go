package build

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	pageSize16K = 16 << 10

	segmentLoad  = 1
	segmentRELRO = 0x6474e552

	segmentWritable = 2

	// The program headers follow the ELF header in every library the NDK
	// links. Reading this much avoids unpacking whole libraries.
	libraryPrefix = 64 << 10
)

// pageSupport says whether a 64-bit library can run on a device with 16 KB
// memory pages. The two rules are those of
// https://developer.android.com/guide/practices/page-sizes.
type pageSupport struct {
	loadAligned  bool
	relroAligned bool
}

var errNotELF = errors.New("not a 64-bit ELF file")

func readPageSupport(r io.Reader) (pageSupport, error) {
	b, err := io.ReadAll(io.LimitReader(r, libraryPrefix))
	if err != nil {
		return pageSupport{}, err
	}
	// 64-bit, little-endian: the only kind Android has on arm64 and x86_64.
	if len(b) < 6 || string(b[:6]) != "\x7fELF\x02\x01" {
		return pageSupport{}, errNotELF
	}
	if len(b) < 64 {
		return pageSupport{}, errTruncated
	}
	start := binary.LittleEndian.Uint64(b[32:])
	size := uint64(binary.LittleEndian.Uint16(b[54:]))
	count := uint64(binary.LittleEndian.Uint16(b[56:]))
	if count > 0 && (size < 56 || start > uint64(len(b)) || size*count > uint64(len(b))-start) {
		return pageSupport{}, errTruncated
	}
	type span struct{ start, end uint64 }
	var writable, relros []span
	support := pageSupport{loadAligned: true, relroAligned: true}
	for i := range count {
		h := b[start+i*size:]
		address := binary.LittleEndian.Uint64(h[16:])
		segment := span{address, address + binary.LittleEndian.Uint64(h[40:])}
		switch binary.LittleEndian.Uint32(h) {
		case segmentLoad:
			if binary.LittleEndian.Uint32(h[4:])&segmentWritable != 0 {
				writable = append(writable, segment)
			}
			if binary.LittleEndian.Uint64(h[48:]) < pageSize16K {
				support.loadAligned = false
			}
		case segmentRELRO:
			relros = append(relros, segment)
		}
	}
	// The linker makes the whole last page of the protected part read-only.
	// That breaks a library with writable data in the rest of the page. The
	// protected part can end beyond its segment, padded to a smaller page.
	for _, relro := range relros {
		pageEnd := (relro.end + pageSize16K - 1) / pageSize16K * pageSize16K
		for _, data := range writable {
			if max(data.start, relro.end) < min(data.end, pageEnd) {
				support.relroAligned = false
			}
		}
	}
	return support, nil
}
