package xsd

import (
	"fmt"
	"sync"

	"github.com/worldiety/einvoice-validator/rules"
)

// Paths of the embedded entry schemas in [rules.FS].
const (
	CIIPath           = "kosit/resources/cii/16b/xsd/CrossIndustryInvoice_100pD16B.xsd"
	UBLInvoicePath    = "kosit/resources/ubl/2.1/xsd/maindoc/UBL-Invoice-2.1.xsd"
	UBLCreditNotePath = "kosit/resources/ubl/2.1/xsd/maindoc/UBL-CreditNote-2.1.xsd"
)

// Profile is a Factur-X (ZUGFeRD 2) profile.
type Profile string

// The Factur-X profiles with an embedded schema.
const (
	Minimum  Profile = "MINIMUM"
	BasicWL  Profile = "BASIC-WL"
	Basic    Profile = "BASIC"
	EN16931  Profile = "EN16931"
	Extended Profile = "EXTENDED"
)

// Profiles lists the Factur-X profiles from the smallest to the largest.
var Profiles = []Profile{Minimum, BasicWL, Basic, EN16931, Extended}

// FacturXPath returns the path of the entry schema of a Factur-X profile
// in [rules.FS].
func FacturXPath(p Profile) (string, bool) {
	switch p {
	case Minimum, Basic, EN16931, Extended:
		return fmt.Sprintf("facturx/schema/ZF_250/%s/FACTUR-X_%s.xsd", p, p), true
	case BasicWL:
		return "facturx/schema/ZF_250/BASIC-WL/FACTUR-X_BASICWL.xsd", true
	}
	return "", false
}

var (
	ciiOnce        = sync.OnceValues(func() (*Schema, error) { return Load(rules.FS, CIIPath) })
	invoiceOnce    = sync.OnceValues(func() (*Schema, error) { return Load(rules.FS, UBLInvoicePath) })
	creditNoteOnce = sync.OnceValues(func() (*Schema, error) { return Load(rules.FS, UBLCreditNotePath) })
	facturXOnce    = func() map[Profile]func() (*Schema, error) {
		m := map[Profile]func() (*Schema, error){}
		for _, p := range Profiles {
			path, _ := FacturXPath(p)
			m[p] = sync.OnceValues(func() (*Schema, error) { return Load(rules.FS, path) })
		}
		return m
	}()
)

// CII returns the UN/CEFACT Cross Industry Invoice D16B schema (uncoupled
// code lists) used by KoSIT for XRechnung CII. It is loaded once.
func CII() (*Schema, error) { return ciiOnce() }

// UBLInvoice returns the OASIS UBL 2.1 Invoice schema. It is loaded once.
func UBLInvoice() (*Schema, error) { return invoiceOnce() }

// UBLCreditNote returns the OASIS UBL 2.1 CreditNote schema. It is loaded
// once.
func UBLCreditNote() (*Schema, error) { return creditNoteOnce() }

// FacturX returns the schema of a Factur-X 1.0 (ZUGFeRD 2.x) profile. It is
// loaded once per profile.
func FacturX(p Profile) (*Schema, error) {
	f, ok := facturXOnce[p]
	if !ok {
		return nil, fmt.Errorf("xsd: unknown Factur-X profile %q", p)
	}
	return f()
}
