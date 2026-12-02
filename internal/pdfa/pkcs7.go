// SPDX-License-Identifier: MPL-2.0
//
// This file is a Go port of parts of veraPDF Library core and veraPDF
// Validation (https://verapdf.org), Copyright (c) 2015-2026 veraPDF
// Consortium. veraPDF is licensed under the GPLv3+ or the MPLv2+; this port
// is licensed under the Mozilla Public License 2.0. Go port Copyright (c)
// 2026 worldiety GmbH.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package pdfa

import (
	"bytes"
	"errors"
)

// This file ports veraPDF's PKCS#7 reader (org.verapdf.pdfa.parsers.pkcs7,
// derived from sun.security.pkcs.PKCS7), which decides 6.4.3-2 and
// 6.4.3-3: GFPKCSDataObject counts the certificates and SignerInfos of a
// signature's Contents and treats any parse error as an object without
// certificates and SignerInfos.

var errDER = errors.New("invalid DER data")

// derBuffer mirrors InputBuffer, a ByteArrayInputStream: buf is the whole
// array, count the end of the readable part.
type derBuffer struct {
	buf             []byte
	pos, count, mrk int
}

func newDERBuffer(b []byte) *derBuffer { return &derBuffer{buf: b, count: len(b)} }

func (b *derBuffer) read() int {
	if b.pos < b.count {
		b.pos++
		return int(b.buf[b.pos-1])
	}
	return -1
}

func (b *derBuffer) readInto(p []byte) int {
	n := copy(p, b.buf[b.pos:b.count])
	b.pos += n
	return n
}

func (b *derBuffer) available() int { return b.count - b.pos }
func (b *derBuffer) skip(n int)     { b.pos += min(n, b.available()) }
func (b *derBuffer) mark()          { b.mrk = b.pos }
func (b *derBuffer) reset()         { b.pos = b.mrk }

func (b *derBuffer) dup() *derBuffer {
	d := *b
	d.mrk = d.pos
	return &d
}

func (b *derBuffer) truncate(n int) error {
	if n > b.available() {
		return errDER
	}
	b.count = b.pos + n
	return nil
}

func (b *derBuffer) peek() (int, error) {
	if b.pos < b.count {
		return int(int8(b.buf[b.pos])), nil
	}
	return 0, errDER
}

// bigInteger mirrors InputBuffer.getBigInteger: it copies from the whole
// array (an index error past it) and fails for zero length as
// java.math.BigInteger does.
func (b *derBuffer) bigInteger(n int) error {
	if n <= 0 || b.pos+n > len(b.buf) {
		return errDER
	}
	b.skip(n)
	return nil
}

func (b *derBuffer) bitString() error {
	if b.pos >= len(b.buf) {
		return errDER
	}
	pad := int(int8(b.buf[b.pos]))
	if pad < 0 || pad > 7 || b.available() < 1 {
		return errDER
	}
	b.skip(b.available())
	return nil
}

func (b *derBuffer) remaining() []byte {
	if b.available() <= 0 {
		return nil
	}
	return bytes.Clone(b.buf[b.pos:b.count])
}

// derStream mirrors DEREncodedInputStream.
type derStream struct {
	in  *derBuffer
	tag byte
}

func newDERStream(data []byte) (*derStream, error) {
	if len(data) < 2 {
		return nil, errDER
	}
	if isIndefinite(int(data[1])) {
		conv := convertIndefinite(data)
		if conv == nil {
			return nil, errDER
		}
		data = conv
	}
	s := &derStream{in: newDERBuffer(data)}
	s.in.mark()
	return s, nil
}

func streamOver(b *derBuffer) *derStream {
	b.mark()
	return &derStream{in: b}
}

func (s *derStream) value() (*derValue, error) { return newDERValue(s.in) }

func (s *derStream) oid() ([]byte, error) {
	if s.in.read() != 0x06 {
		return nil, errDER
	}
	n, err := defLength(s.in)
	if err != nil || n > s.in.available() {
		return nil, errDER
	}
	oid := make([]byte, n)
	s.in.readInto(oid)
	if n < 1 || oid[n-1]&0x80 != 0 {
		return nil, errDER
	}
	for i, c := range oid {
		if c == 0x80 && (i == 0 || oid[i-1]&0x80 == 0) {
			return nil, errDER
		}
	}
	return oid, nil
}

func (s *derStream) bigInteger() error {
	if s.in.read() != 0x02 {
		return errDER
	}
	n, err := defLength(s.in)
	if err != nil {
		return err
	}
	return s.in.bigInteger(n)
}

func (s *derStream) sequence() ([]*derValue, error) {
	s.tag = byte(s.in.read())
	if s.tag != 0x30 {
		return nil, errDER
	}
	return s.readValues()
}

func (s *derStream) set(implicit bool) ([]*derValue, error) {
	s.tag = byte(s.in.read())
	if s.tag != 0x31 && !implicit {
		return nil, errDER
	}
	return s.readValues()
}

func (s *derStream) readValues() ([]*derValue, error) {
	lb := int(int8(byte(s.in.read())))
	n, err := derLength(lb, s.in)
	if err != nil {
		return nil, err
	}
	if n == -1 {
		conv := convertStream(s.in, byte(lb), s.tag)
		if conv == nil {
			return nil, errDER
		}
		s.in = newDERBuffer(conv)
		if int(int8(s.tag)) != s.in.read() { // Java compares a signed byte
			return nil, errDER
		}
		if n, err = defLength(s.in); err != nil {
			return nil, err
		}
	}
	if n == 0 {
		return nil, nil
	}
	sub := s
	if s.in.available() != n {
		b := s.in.dup()
		if err := b.truncate(n); err != nil {
			return nil, err
		}
		s.in.skip(n)
		sub = streamOver(b)
	}
	var values []*derValue
	for {
		v, err := newDERValue(sub.in)
		if err != nil {
			return nil, err
		}
		values = append(values, v)
		if sub.in.available() <= 0 {
			break
		}
	}
	return values, nil
}

func defLength(b *derBuffer) (int, error) {
	n, err := derLength(b.read(), b)
	if err != nil || n < 0 {
		return 0, errDER
	}
	return n, nil
}

// derLength mirrors DEREncodedInputStream.getLength; -1 means indefinite.
func derLength(lb int, b *derBuffer) (int, error) {
	if lb == -1 {
		return 0, errDER
	}
	if lb&0x80 == 0 {
		return lb, nil
	}
	lb &= 0x7F
	if lb == 0 {
		return -1, nil
	}
	if lb > 4 {
		return 0, errDER
	}
	v := int32(0xFF & b.read())
	if v == 0 {
		return 0, errDER
	}
	for lb--; lb > 0; lb-- {
		v = v<<8 + int32(0xFF&b.read())
	}
	if v <= 127 {
		return 0, errDER
	}
	return int(v), nil
}

// derValue mirrors DEREncodedValue.
type derValue struct {
	tag    byte
	in     *derStream
	length int
}

func newDERValue(b *derBuffer) (*derValue, error) {
	v := &derValue{tag: byte(b.read())}
	lb := int(int8(byte(b.read())))
	n, err := derLength(lb, b)
	if err != nil {
		return nil, err
	}
	if n == -1 {
		conv := convertStream(b.dup(), byte(lb), v.tag)
		if conv == nil {
			return nil, errDER
		}
		buf := newDERBuffer(conv)
		if int(int8(v.tag)) != buf.read() { // Java compares a signed byte
			return nil, errDER
		}
		if n, err = defLength(buf); err != nil {
			return nil, err
		}
		inner := buf.dup()
		if err := inner.truncate(n); err != nil {
			return nil, err
		}
		v.in, v.length = streamOver(inner), n
		b.skip(n + 2)
		return v, nil
	}
	inner := b.dup()
	if err := inner.truncate(n); err != nil {
		return nil, err
	}
	v.in, v.length = streamOver(inner), n
	b.skip(n)
	return v, nil
}

func (v *derValue) isConstructed() bool { return v.tag&0x20 == 0x20 }

func (v *derValue) isContextSpecific(t byte) bool { return v.tag&0xC0 == 0x80 && v.tag&0x1F == t }

func (v *derValue) bigInteger() error {
	if v.tag != 0x02 {
		return errDER
	}
	return v.in.in.bigInteger(v.in.in.available())
}

func (v *derValue) stream() (*derStream, error) {
	if v.tag != 0x31 && v.tag != 0x30 {
		return nil, errDER
	}
	return streamOver(v.in.in), nil
}

// bytes mirrors DEREncodedValue.toByteArray: the encoding with a definite
// length, read from the start of the value.
func (v *derValue) bytes() ([]byte, error) {
	b := v.in.in
	b.pos = b.mrk
	if v.length > b.available() {
		return nil, errDER
	}
	out := append([]byte{v.tag}, derLenBytes(v.length)...)
	out = append(out, b.buf[b.pos:b.pos+v.length]...)
	b.pos = b.mrk
	return out, nil
}

func derLenBytes(n int) []byte {
	switch {
	case n >= 1<<24:
		return []byte{0x84, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	case n >= 1<<16:
		return []byte{0x83, byte(n >> 16), byte(n >> 8), byte(n)}
	case n >= 1<<8:
		return []byte{0x82, byte(n >> 8), byte(n)}
	case n >= 128:
		return []byte{0x81, byte(n)}
	}
	return []byte{byte(n)}
}

func isIndefinite(lb int) bool { return lb&0x80 == 0x80 && lb&0x7F == 0 }

// convertStream mirrors IndefiniteLengthConverter.convertStream for a
// byte array stream: all remaining bytes are converted at once.
func convertStream(b *derBuffer, lb, tag byte) []byte {
	data := append([]byte{tag, lb}, b.buf[b.pos:b.count]...)
	b.pos = b.count
	return convertIndefinite(data)
}

// convertIndefinite mirrors IndefiniteLengthConverter.convertBytes: the
// indefinite lengths of the first element are replaced by definite ones
// (end-of-contents markers removed); the bytes after the element are
// kept. It returns nil if the element is incomplete.
func convertIndefinite(data []byte) []byte {
	var pending []int // positions after indefinite length bytes, -1 once resolved
	var resolved [][]byte
	unresolved, totalLen := 0, 0
	idx, size, unused := 0, len(data), 0
	for idx < size {
		if idx+2 > size {
			return nil
		}
		// parseTag
		if data[idx+1] == 0 && data[idx]&0x1F == 0 && data[idx]&0xC0 == 0 && data[idx]&0x20 == 0 {
			i, enc := len(pending)-1, 0
			for ; i >= 0 && pending[i] < 0; i-- {
				enc += len(resolved[i]) - 3
			}
			if i < 0 {
				return nil
			}
			lenBytes := derLenBytes(idx + enc - pending[i])
			resolved[i], pending[i] = lenBytes, -1
			unresolved--
			totalLen += len(lenBytes) - 3
		}
		idx++
		// parseLen
		n := 0
		lb := int(data[idx])
		idx++
		switch {
		case isIndefinite(lb):
			pending = append(pending, idx)
			resolved = append(resolved, nil)
			unresolved++
		case lb&0x80 == 0:
			n = lb
		default:
			lb &= 0x7F
			if lb > 4 {
				return nil
			}
			if size-idx < lb+1 {
				return nil
			}
			v := int32(0)
			for range lb {
				v = v<<8 + int32(data[idx])
				idx++
			}
			if v < 0 {
				return nil
			}
			n = int(v)
		}
		idx += n
		if unresolved == 0 {
			if idx > size {
				return nil // Java fails with an index error
			}
			unused = size - idx
			size = idx
			break
		}
	}
	if unresolved != 0 {
		return nil
	}
	out := make([]byte, 0, size+totalLen+unused)
	idx, k := 0, 0
	for idx < size {
		// writeTag, skipping end-of-contents markers
		for idx < size {
			tag := data[idx]
			idx++
			if idx < size && data[idx] == 0 && tag&0x1F == 0 && tag&0xC0 == 0 && tag&0x20 == 0 {
				idx++
				continue
			}
			out = append(out, tag)
			break
		}
		if idx >= size {
			break
		}
		// writeLenAndVal
		lb := int(data[idx])
		idx++
		if isIndefinite(lb) {
			if k < len(resolved) {
				out = append(out, resolved[k]...)
			}
			k++
			continue
		}
		n := lb
		if lb&0x80 != 0 {
			n = 0
			for range lb & 0x7F {
				if idx >= len(data) {
					return nil
				}
				n = n<<8 + int(data[idx])
				idx++
			}
		}
		out = append(out, derLenBytes(n)...)
		if idx+n > len(data) {
			return nil
		}
		out = append(out, data[idx:idx+n]...)
		idx += n
	}
	return append(out, data[size:size+unused]...)
}

var (
	oidSignedData    = []byte{42, 0x86, 72, 0x86, 0xF7, 13, 1, 7, 2}
	oidOldSignedData = []byte{42, 0x86, 72, 0xC3, 0xFB, 77, 1, 7, 2}
)

// parsePKCS7 mirrors veraPDF's PKCS7 class as used by GFPKCSDataObject:
// it returns the number of certificates and SignerInfos, or zero for both
// if the data cannot be parsed or is not signed data.
func parsePKCS7(der []byte) (certs, signers int) {
	in, err := newDERStream(der)
	if err != nil {
		return 0, 0
	}
	in.in.mark()
	c, s, err := pkcs7Parse(in, false)
	if err != nil {
		in.in.reset()
		if c, s, err = pkcs7Parse(in, true); err != nil {
			return 0, 0
		}
	}
	return c, s
}

func pkcs7Parse(in *derStream, oldStyle bool) (int, int, error) {
	contentType, content, err := contentInfo(in, oldStyle)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case bytes.Equal(contentType, oidSignedData):
		return parseSignedData(content, false)
	case bytes.Equal(contentType, oidOldSignedData):
		return parseSignedData(content, true)
	}
	return 0, 0, nil
}

func contentInfo(in *derStream, oldStyle bool) ([]byte, *derValue, error) {
	info, err := in.sequence()
	if err != nil {
		return nil, nil, err
	}
	if len(info) != 1 && len(info) != 2 {
		return nil, nil, errDER
	}
	b, err := info[0].bytes()
	if err != nil {
		return nil, nil, err
	}
	s, err := newDERStream(b)
	if err != nil {
		return nil, nil, err
	}
	ct, err := s.oid()
	if err != nil {
		return nil, nil, err
	}
	switch {
	case oldStyle:
		if len(info) < 2 {
			return nil, nil, errDER
		}
		return ct, info[1], nil
	case len(info) == 2:
		b, err := info[1].bytes()
		if err != nil {
			return nil, nil, err
		}
		s, err := newDERStream(b)
		if err != nil {
			return nil, nil, err
		}
		vals, err := s.set(true)
		if err != nil || len(vals) == 0 {
			return nil, nil, errDER
		}
		return ct, vals[0], nil
	}
	return ct, nil, nil
}

func parseSignedData(v *derValue, old bool) (int, int, error) {
	if v == nil {
		return 0, 0, errDER
	}
	dis, err := v.stream()
	if err != nil {
		return 0, 0, err
	}
	if err := dis.bigInteger(); err != nil {
		return 0, 0, err
	}
	if _, err := dis.set(false); err != nil {
		return 0, 0, err
	}
	if _, _, err := contentInfo(dis, false); err != nil {
		return 0, 0, err
	}
	certs := 0
	if old {
		vals, err := dis.set(false)
		if err != nil {
			return 0, 0, err
		}
		for _, cv := range vals {
			if err := parseX509(cv); err != nil {
				return 0, 0, err
			}
			certs++
		}
		if _, err := dis.set(false); err != nil { // CRLs
			return 0, 0, err
		}
	} else {
		if p, err := dis.in.peek(); err != nil {
			return 0, 0, err
		} else if byte(p) == 0xA0 {
			vals, err := dis.set(true)
			if err != nil {
				return 0, 0, err
			}
			for _, cv := range vals {
				if cv.tag != 0x30 {
					continue
				}
				if err := parseX509(cv); err != nil {
					return 0, 0, err
				}
				certs++
			}
		}
		if p, err := dis.in.peek(); err != nil {
			return 0, 0, err
		} else if byte(p) == 0xA1 {
			if _, err := dis.set(true); err != nil {
				return 0, 0, err
			}
		}
	}
	si, err := dis.set(false)
	if err != nil {
		return 0, 0, err
	}
	return certs, len(si), nil
}

// parseX509 mirrors X509CertificateImpl.parse: a structural check of the
// certificate, without verifying it.
func parseX509(v *derValue) error {
	if v.tag != 0x30 {
		return errDER
	}
	var seq [3]*derValue
	for i := range seq {
		var err error
		if seq[i], err = v.in.value(); err != nil {
			return err
		}
	}
	if v.in.in.available() != 0 {
		return errDER
	}
	algID, err := parseAlgID(seq[1])
	if err != nil {
		return err
	}
	if seq[2].tag != 0x03 {
		return errDER
	}
	if err := seq[2].in.in.bitString(); err != nil {
		return err
	}
	if seq[0].tag != 0x30 {
		return errDER
	}
	return parseTBSCertificate(seq[0].in, algID)
}

func parseAlgID(v *derValue) ([]byte, error) {
	in, err := v.stream()
	if err != nil || v.tag != 0x30 {
		return nil, errDER
	}
	id, err := in.oid()
	if err != nil {
		return nil, err
	}
	if in.in.available() != 0 {
		params, err := in.value()
		if err != nil {
			return nil, err
		}
		if params.tag == 0x05 && params.length != 0 {
			return nil, errDER
		}
	}
	if in.in.available() != 0 {
		return nil, errDER
	}
	return id, nil
}

func parseTBSCertificate(in *derStream, algID []byte) error {
	version := 0
	tmp, err := in.value()
	if err != nil {
		return err
	}
	if tmp.isContextSpecific(0) {
		if tmp.isConstructed() {
			inner, err := tmp.in.value()
			if err != nil {
				return err
			}
			// a java.math.BigInteger that must be non-empty and an int
			b := inner.in.in
			if inner.tag != 0x02 || b.available() <= 0 || !smallBigInt(b.buf[b.pos:b.count]) {
				return errDER
			}
			version = javaIntValue(b.buf[b.pos:b.count])
			b.skip(b.available())
		}
		if tmp, err = in.value(); err != nil {
			return err
		}
	}
	if err := tmp.bigInteger(); err != nil {
		return err
	}
	sig, err := in.value()
	if err != nil {
		return err
	}
	id, err := parseAlgID(sig)
	if err != nil {
		return err
	}
	if !bytes.Equal(id, algID) {
		return errDER
	}
	names, err := parseX500Name(in)
	if err != nil {
		return err
	}
	if err := validateX500Name(names); err != nil {
		return err
	}
	if err := parseValidity(in); err != nil {
		return err
	}
	if names, err = parseX500Name(in); err != nil {
		return err
	}
	if version == 0 {
		if err := validateX500Name(names); err != nil {
			return err
		}
	}
	spki, err := in.value()
	if err != nil {
		return err
	}
	if spki.tag != 0x30 {
		return errDER
	}
	alg, err := spki.in.value()
	if err != nil {
		return err
	}
	if _, err := parseAlgID(alg); err != nil {
		return err
	}
	if in.in.available() == 0 {
		return nil
	}
	if version == 0 {
		return errDER
	}
	if tmp, err = in.value(); err != nil {
		return err
	}
	if tmp.isContextSpecific(1) {
		if in.in.available() == 0 {
			return nil
		}
		if tmp, err = in.value(); err != nil {
			return err
		}
	}
	if tmp.isContextSpecific(2) {
		if in.in.available() == 0 {
			return nil
		}
		if _, err := in.value(); err != nil {
			return err
		}
	}
	if version != 2 {
		return errDER
	}
	return nil
}

// smallBigInt reports whether a two's complement integer fits Java's int.
func smallBigInt(b []byte) bool {
	for len(b) > 1 && (b[0] == 0 && b[1]&0x80 == 0 || b[0] == 0xFF && b[1]&0x80 != 0) {
		b = b[1:]
	}
	return len(b) <= 4
}

func javaIntValue(b []byte) int {
	v := int64(int8(b[0]))
	for _, c := range b[1:] {
		v = v<<8 | int64(c)
	}
	return int(int32(v))
}

// parseX500Name mirrors X509CertificateImpl.parseX500Name, including its
// retry that wraps the remaining bytes in a sequence.
func parseX500Name(in *derStream) ([]*derValue, error) {
	rest := in.in.remaining()
	vals, err := in.sequence()
	if err == nil {
		return vals, nil
	}
	if rest == nil {
		return nil, nil
	}
	wrapped := append([]byte{0x30}, derLenBytes(len(rest))...)
	s, err := newDERStream(append(wrapped, rest...))
	if err != nil {
		return nil, err
	}
	return s.sequence()
}

func validateX500Name(names []*derValue) error {
	for _, n := range names {
		if n.tag != 0x31 {
			return errDER
		}
		b, err := n.bytes()
		if err != nil {
			return err
		}
		s, err := newDERStream(b)
		if err != nil {
			return err
		}
		set, err := s.set(false)
		if err != nil {
			return err
		}
		if len(set) == 0 {
			return errDER
		}
	}
	return nil
}

func parseValidity(in *derStream) error {
	v, err := in.value()
	if err != nil {
		return err
	}
	if v.tag != 0x30 || v.in.in.available() == 0 {
		return errDER
	}
	b, err := v.bytes()
	if err != nil {
		return err
	}
	s, err := newDERStream(b)
	if err != nil {
		return err
	}
	seq, err := s.sequence()
	if err != nil {
		return err
	}
	isTime := func(t byte) bool { return t == 0x17 || t == 0x18 }
	if len(seq) != 2 || !isTime(seq[0].tag) || !isTime(seq[1].tag) {
		return errDER
	}
	return nil
}
