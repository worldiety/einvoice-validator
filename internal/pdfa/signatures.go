package pdfa

import (
	"bytes"
	"encoding/asn1"
	"regexp"

	"github.com/worldiety/einvoice-validator/internal/pdf"
)

// checkSignatures checks the signature dictionaries of signature fields
// and of the DocMDP permission (6.4.3).
func (c *checker) checkSignatures() {
	sigs := map[pdf.Ref]bool{}
	var direct []pdf.Dict
	add := func(o pdf.Object) {
		if r, ok := o.(pdf.Ref); ok {
			if sigs[r] {
				return
			}
			sigs[r] = true
		} else if d := c.dict(o); d != nil {
			direct = append(direct, d)
			return
		}
	}
	cat := c.doc.Catalog()
	if perms := c.dict(cat.Get("Perms")); perms != nil {
		if v := perms.Get("DocMDP"); v != nil {
			add(v)
		}
	}
	if af := c.dict(cat.Get("AcroForm")); af != nil {
		visited := map[pdf.Ref]bool{}
		var walk func(f pdf.Object, depth int)
		walk = func(f pdf.Object, depth int) {
			if depth > 32 {
				return
			}
			if r, ok := f.(pdf.Ref); ok {
				if visited[r] {
					return
				}
				visited[r] = true
			}
			d := c.dict(f)
			if d == nil {
				return
			}
			if c.fieldType(d) == "Sig" {
				if v := d.Get("V"); c.dict(v) != nil {
					add(v)
				}
			}
			for _, k := range c.array(d.Get("Kids")) {
				walk(k, depth+1)
			}
		}
		for _, f := range c.array(af.Get("Fields")) {
			walk(f, 0)
		}
	}
	for r := range sigs {
		c.checkSignature(c.dict(r), r.String())
	}
	for _, d := range direct {
		c.checkSignature(d, "signature")
	}
}

var eofRE = regexp.MustCompile(`%%EOF(\r\n|\r|\n)?`)

func (c *checker) checkSignature(d pdf.Dict, l string) {
	if d == nil {
		return
	}
	data := c.doc.Data()
	br := c.array(d.Get("ByteRange"))
	ok := len(br) == 4
	var v [4]int64
	for i := range min(4, len(br)) {
		v[i], _ = pdf.AsInt(c.resolve(br[i]))
	}
	if ok {
		ok = v[0] == 0 && v[1] > 0 && v[2] >= v[1]+2 && v[3] >= 0 && v[2] <= int64(len(data)) && v[1] < int64(len(data))
	}
	if ok {
		// the gap must be exactly the hexadecimal Contents string
		ok = data[v[1]] == '<' && data[v[2]-1] == '>'
		if ok {
			gap := data[v[1]+1 : v[2]-1]
			for _, b := range gap {
				if _, hex := hexDigit(b); !hex && !isPDFWhite(b) {
					ok = false
					break
				}
			}
		}
		end := v[2] + v[3]
		covers := end == int64(len(data))
		if !covers {
			for _, m := range eofRE.FindAllIndex(data, -1) {
				if int64(m[1]) == end {
					covers = true
				}
			}
		}
		ok = ok && covers
	}
	if !ok {
		c.fail("6.4.3-1", l, "ByteRange %s", pdf.Format(d.Get("ByteRange")))
	}
	contents, isStr := c.resolve(d.Get("Contents")).(pdf.String)
	sub := c.name(d.Get("SubFilter"))
	if !isStr || (sub != "adbe.pkcs7.detached" && sub != "adbe.pkcs7.sha1" && sub != "ETSI.CAdES.detached" && sub != "") {
		return
	}
	certs, signers, err := parsePKCS7(contents.Value)
	if err != nil {
		c.fail("6.4.3-2", l, "the signature is not a valid PKCS#7 object: %v", err)
		return
	}
	if certs == 0 {
		c.fail("6.4.3-2", l, "no certificate")
	}
	if signers != 1 {
		c.fail("6.4.3-3", l, "%d SignerInfo structures", signers)
	}
}

func hexDigit(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9', b >= 'a' && b <= 'f', b >= 'A' && b <= 'F':
		return b, true
	}
	return 0, false
}

func isPDFWhite(b byte) bool {
	return b == 0 || b == '\t' || b == '\n' || b == '\f' || b == '\r' || b == ' '
}

// parsePKCS7 returns the number of certificates and SignerInfos of a DER
// encoded PKCS#7 / CMS SignedData object.
func parsePKCS7(der []byte) (certs, signers int, err error) {
	der = bytes.TrimRight(der, "\x00")
	var ci struct {
		ContentType asn1.ObjectIdentifier
		Content     asn1.RawValue `asn1:"explicit,tag:0"`
	}
	if _, err := asn1.Unmarshal(der, &ci); err != nil {
		return 0, 0, err
	}
	var sd struct {
		Version          int
		DigestAlgorithms asn1.RawValue
		ContentInfo      asn1.RawValue
		Certificates     asn1.RawValue `asn1:"optional,tag:0"`
		CRLs             asn1.RawValue `asn1:"optional,tag:1"`
		SignerInfos      asn1.RawValue
	}
	if _, err := asn1.Unmarshal(ci.Content.Bytes, &sd); err != nil {
		return 0, 0, err
	}
	rest := sd.Certificates.Bytes
	for len(rest) > 0 && certs < 1000 {
		var cert asn1.RawValue
		rest, err = asn1.Unmarshal(rest, &cert)
		if err != nil {
			break
		}
		certs++
	}
	rest = sd.SignerInfos.Bytes
	for len(rest) > 0 && signers < 1000 {
		var si asn1.RawValue
		rest, err = asn1.Unmarshal(rest, &si)
		if err != nil {
			break
		}
		signers++
	}
	return certs, signers, nil
}
