package build

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"path"
	"strings"
	"time"
)

// Certificate describes the certificate a build is signed with.
type Certificate struct {
	// SHA256 is written the way Play Console shows it.
	SHA256 string `json:"sha256"`
	// Subject and NotAfter are empty when the certificate cannot be read.
	Subject  string `json:"subject,omitempty"`
	NotAfter string `json:"notAfter,omitempty"`

	parsed *x509.Certificate
}

func newCertificate(der []byte) *Certificate {
	sum := sha256.Sum256(der)
	c := &Certificate{SHA256: formatFingerprint(hex.EncodeToString(sum[:]))}
	if parsed, err := x509.ParseCertificate(der); err == nil {
		c.parsed = parsed
		c.Subject = parsed.Subject.String()
		c.NotAfter = parsed.NotAfter.UTC().Format(time.RFC3339)
	}
	return c
}

func formatFingerprint(digits string) string {
	pairs := make([]string, 0, len(digits)/2)
	for i := 0; i+2 <= len(digits); i += 2 {
		pairs = append(pairs, digits[i:i+2])
	}
	return strings.ToUpper(strings.Join(pairs, ":"))
}

// ParseFingerprint accepts a SHA-256 certificate fingerprint with or
// without colons.
func ParseFingerprint(s string) (string, error) {
	digits := strings.ReplaceAll(strings.TrimSpace(s), ":", "")
	if raw, err := hex.DecodeString(digits); err != nil || len(raw) != sha256.Size {
		return "", errors.New("a SHA-256 fingerprint has 64 hexadecimal digits")
	}
	return formatFingerprint(digits), nil
}

const (
	signingBlockMagic = "APK Sig Block 42"
	signatureSchemeV2 = 0x7109871a
	signatureSchemeV3 = 0xf05368c0
	maxSigningBlock   = 16 << 20
)

// apkCertificate finds the certificate in the APK Signing Block, preferring
// the newest scheme, and returns nil when there is no block.
// https://source.android.com/docs/security/features/apksigning/v2
func apkCertificate(r io.ReaderAt, size int64) ([]byte, error) {
	directory, err := centralDirectory(r, size)
	if err != nil {
		return nil, err
	}
	if directory < 32 {
		return nil, nil
	}
	footer := make([]byte, 24)
	if _, err := r.ReadAt(footer, directory-24); err != nil {
		return nil, err
	}
	if string(footer[8:]) != signingBlockMagic {
		return nil, nil
	}
	// The size leaves out the copy of itself that starts the block.
	length := binary.LittleEndian.Uint64(footer)
	if length < 24 || length > maxSigningBlock || int64(length) > directory-8 {
		return nil, errTruncated
	}
	pairs := make([]byte, length-24)
	if _, err := r.ReadAt(pairs, directory-int64(length)); err != nil {
		return nil, err
	}
	schemes := map[uint32][]byte{}
	for len(pairs) > 0 {
		if len(pairs) < 12 {
			return nil, errTruncated
		}
		n := binary.LittleEndian.Uint64(pairs)
		if n < 4 || n > uint64(len(pairs)-8) {
			return nil, errTruncated
		}
		schemes[binary.LittleEndian.Uint32(pairs[8:])] = pairs[12 : 8+n]
		pairs = pairs[8+n:]
	}
	for _, id := range []uint32{signatureSchemeV3, signatureSchemeV2} {
		if block, ok := schemes[id]; ok {
			return schemeCertificate(block)
		}
	}
	return nil, nil
}

// schemeCertificate takes the first certificate of the first signer:
// signers > signer > signed data > digests, certificates > certificate.
func schemeCertificate(b []byte) ([]byte, error) {
	var err error
	for range 3 {
		if b, _, err = lengthPrefixed(b); err != nil {
			return nil, err
		}
	}
	if _, b, err = lengthPrefixed(b); err != nil {
		return nil, err
	}
	for range 2 {
		if b, _, err = lengthPrefixed(b); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func lengthPrefixed(b []byte) (value, rest []byte, err error) {
	if len(b) < 4 {
		return nil, nil, errTruncated
	}
	n := binary.LittleEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return nil, nil, errTruncated
	}
	return b[4 : 4+n], b[4+n:], nil
}

// centralDirectory returns the offset of the ZIP central directory.
func centralDirectory(r io.ReaderAt, size int64) (int64, error) {
	const record, maxComment = 22, 1<<16 - 1
	tail := make([]byte, min(size, record+maxComment))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil && err != io.EOF {
		return 0, err
	}
	for i := len(tail) - record; i >= 0; i-- {
		if string(tail[i:i+4]) == "PK\x05\x06" && int(binary.LittleEndian.Uint16(tail[i+20:])) == len(tail)-i-record {
			offset := int64(binary.LittleEndian.Uint32(tail[i+16:]))
			if offset > size {
				return 0, errTruncated
			}
			return offset, nil
		}
	}
	return 0, errors.New("no end of central directory record")
}

// jarCertificate finds the certificate of a JAR signature, which is how an
// app bundle is signed. It returns nil when there is none.
func jarCertificate(files []*zip.File) ([]byte, error) {
	for _, f := range files {
		dir, name := path.Split(f.Name)
		if !strings.EqualFold(dir, "META-INF/") {
			continue
		}
		switch strings.ToUpper(path.Ext(name)) {
		case ".RSA", ".DSA", ".EC":
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			return pkcs7Certificate(b)
		}
	}
	return nil, nil
}

// pkcs7Certificate returns the signer's certificate from PKCS #7 signed
// data (RFC 2315, section 9).
func pkcs7Certificate(b []byte) ([]byte, error) {
	var content struct {
		Type asn1.ObjectIdentifier
		Data asn1.RawValue `asn1:"explicit,tag:0"`
	}
	if _, err := asn1.Unmarshal(b, &content); err != nil {
		return nil, err
	}
	var signed struct {
		Version      int
		Digests      asn1.RawValue
		Content      asn1.RawValue
		Certificates asn1.RawValue `asn1:"optional,tag:0"`
		CRLs         asn1.RawValue `asn1:"optional,tag:1"`
		Signers      []struct {
			Version int
			Issuer  struct {
				Name   asn1.RawValue
				Serial *big.Int
			}
		} `asn1:"set"`
	}
	if _, err := asn1.Unmarshal(content.Data.Bytes, &signed); err != nil {
		return nil, err
	}
	var first []byte
	for rest := signed.Certificates.Bytes; len(rest) > 0; {
		var der asn1.RawValue
		var err error
		if rest, err = asn1.Unmarshal(rest, &der); err != nil {
			return nil, err
		}
		if first == nil {
			first = der.FullBytes
		}
		if len(signed.Signers) == 0 {
			break
		}
		signer := signed.Signers[0].Issuer
		if parsed, err := x509.ParseCertificate(der.FullBytes); err == nil && signer.Serial != nil &&
			parsed.SerialNumber.Cmp(signer.Serial) == 0 && bytes.Equal(parsed.RawIssuer, signer.Name.FullBytes) {
			return der.FullBytes, nil
		}
	}
	if first == nil {
		return nil, errors.New("the signature holds no certificate")
	}
	return first, nil
}
