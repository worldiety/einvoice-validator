package pdfa

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/pdf/pdftest"
)

// signedDoc builds a signed document. contents is the DER data of the
// signature; br computes the ByteRange from the file, the offsets of the
// Contents value and the file length.
func signedDoc(contents []byte, mod func(d *pdftest.Doc, sig int), br func(data []byte, a, b int) string) []byte {
	d := pdftest.NewDoc()
	h := hex.EncodeToString(contents)
	h += strings.Repeat("0", 4096-len(h))
	sig := d.Add("<</Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 0000000000 0000000000 0000000000] /Contents <" + h + ">>>")
	field := d.Add(fmt.Sprintf("<</FT /Sig /T (Signature) /V %d 0 R>>", sig))
	d.CatalogExtra = fmt.Sprintf("/AcroForm <</Fields [%d 0 R] /SigFlags 3>>", field)
	if mod != nil {
		mod(d, sig)
	}
	data := d.Bytes()
	a := bytes.Index(data, []byte("/Contents <")) + len("/Contents ")
	if a < len("/Contents ") {
		a = bytes.Index(data, []byte("<"+strings.Repeat("00", 16))) // an indirect Contents string
	}
	b := bytes.IndexByte(data[a:], '>') + a + 1
	return bytes.Replace(data, []byte("[0 0000000000 0000000000 0000000000]"), []byte(br(data, a, b)), 1)
}

func toEnd(data []byte, a, b int) string {
	return fmt.Sprintf("[0 %010d %010d %010d]", a, b, len(data)-b)
}

var startXRefRE = regexp.MustCompile(`startxref\s+(\d+)`)

// appendUpdate appends an incremental update with one new object.
func appendUpdate(data []byte) []byte {
	m := startXRefRE.FindAllSubmatch(data, -1)
	prev := string(m[len(m)-1][1])
	var u bytes.Buffer
	u.Write(data)
	off := u.Len()
	u.WriteString("100 0 obj\n<</X 1>>\nendobj\n")
	xref := u.Len()
	fmt.Fprintf(&u, "xref\n100 1\n%010d 00000 n \ntrailer\n<</Size 101 /Root 1 0 R /Prev %s>>\nstartxref\n%d\n%%%%EOF\n", off, prev, xref)
	return u.Bytes()
}

// TestSignatureByteRange pins veraPDF's SignatureParser: the ByteRange
// must leave out the Contents value of the signature dictionary and end
// at the %%EOF of the revision that contains it.
func TestSignatureByteRange(t *testing.T) {
	good := pkcs7(1, 1)
	for _, c := range []struct {
		name string
		data []byte
		fail bool
	}{
		{"whole file", signedDoc(good, nil, toEnd), false},
		{"without the final EOL", signedDoc(good, nil, func(data []byte, a, b int) string {
			return fmt.Sprintf("[0 %010d %010d %010d]", a, b, len(data)-b-1)
		}), true},
		{"gap too wide", signedDoc(good, nil, func(data []byte, a, b int) string {
			return fmt.Sprintf("[0 %010d %010d %010d]", a-1, b, len(data)-b)
		}), true},
		{"Contents as an indirect object", signedDoc(good, func(d *pdftest.Doc, sig int) {
			n := d.Add("<" + strings.Repeat("00", 2048) + ">")
			d.Set(sig, fmt.Sprintf("<</Type /Sig /ByteRange [0 0000000000 0000000000 0000000000] /Contents %d 0 R>>", n))
		}, toEnd), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := slices.Contains(errorRules(validate(t, c.data)), "6.4.3-1")
			if got != c.fail {
				t.Errorf("6.4.3-1 reported = %v, want %v", got, c.fail)
			}
		})
	}
	// an incremental update after the signed revision: the range ends at
	// the %%EOF of the signed revision, with or without its EOL
	signed := signedDoc(good, nil, toEnd)
	updated := appendUpdate(signed)
	if slices.Contains(errorRules(validate(t, updated)), "6.4.3-1") {
		t.Error("6.4.3-1 reported for a signed revision followed by an update")
	}
	short := appendUpdate(signedDoc(good, nil, func(data []byte, a, b int) string {
		return fmt.Sprintf("[0 %010d %010d %010d]", a, b, len(data)-b-1)
	}))
	if slices.Contains(errorRules(validate(t, short)), "6.4.3-1") {
		t.Error("6.4.3-1 reported for a range ending before the EOL after the EOF marker")
	}
	// a range covering the later update does not end at the revision
	whole := signedDoc(good, nil, func(data []byte, a, b int) string {
		return fmt.Sprintf("[0 %010d %010d %010d]", a, b, len(appendUpdate(data))-b)
	})
	if !slices.Contains(errorRules(validate(t, appendUpdate(whole))), "6.4.3-1") {
		t.Error("6.4.3-1 not reported for a range covering a later update")
	}
}

// TestSignaturePKCS7 pins veraPDF's PKCS#7 reader (6.4.3-2, 6.4.3-3).
func TestSignaturePKCS7(t *testing.T) {
	ber := berIndefinite(pkcs7(1, 1))
	if c, s := parsePKCS7(ber); c != 1 || s != 1 {
		t.Errorf("BER with indefinite length: %d certificates, %d SignerInfos", c, s)
	}
	if c, s := parsePKCS7(append(pkcs7(1, 1), 0, 0, 0)); c != 1 || s != 1 {
		t.Errorf("padded: %d certificates, %d SignerInfos", c, s)
	}
	// a certificate that is not an X.509 structure invalidates the object
	bad := bytes.Replace(pkcs7(1, 1), testCertificate(), []byte{0x30, 0x03, 0x02, 0x01, 0x01}, 1)
	if c, s := parsePKCS7(bad); c != 0 || s != 0 {
		t.Errorf("malformed certificate: %d certificates, %d SignerInfos", c, s)
	}
	for _, c := range []struct {
		name     string
		contents []byte
		mod      func(d *pdftest.Doc, sig int)
		want     []string
		not      []string
	}{
		{"valid", pkcs7(1, 1), nil, nil, []string{"6.4.3-2", "6.4.3-3"}},
		{"malformed certificate", bad, nil, []string{"6.4.3-2", "6.4.3-3"}, nil},
		{"not PKCS#7", []byte{1, 2, 3, 4}, func(d *pdftest.Doc, sig int) {
			d.Set(sig, strings.Replace(d.Object(sig).Body, "/adbe.pkcs7.detached", "/adbe.x509.rsa_sha1", 1))
		}, []string{"6.4.3-2", "6.4.3-3"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := errorRules(validate(t, signedDoc(c.contents, c.mod, toEnd)))
			for _, r := range c.want {
				if !slices.Contains(got, r) {
					t.Errorf("%s not reported: %v", r, got)
				}
			}
			for _, r := range c.not {
				if slices.Contains(got, r) {
					t.Errorf("%s reported: %v", r, got)
				}
			}
		})
	}
	// a signature only referenced by the DocMDP permission is not checked
	d := doc(func(d *pdftest.Doc) {
		sig := d.Add("<</Type /Sig /ByteRange [0 1 2 3] /Contents <00>>>")
		d.CatalogExtra = fmt.Sprintf("/Perms <</DocMDP %d 0 R>>", sig)
	})
	if got := errorRules(validate(t, d)); slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, "6.4.3") }) {
		t.Errorf("DocMDP signature checked: %v", got)
	}
}

// berIndefinite re-encodes the outer SEQUENCE of der with an indefinite
// length.
func berIndefinite(der []byte) []byte {
	b := newDERBuffer(der)
	v, err := newDERValue(b)
	if err != nil {
		panic(err)
	}
	body := v.in.in.buf[v.in.in.pos:v.in.in.count]
	return append(append([]byte{0x30, 0x80}, body...), 0, 0)
}
