package xsd

import (
	"testing"
)

func TestLoadEmbedded(t *testing.T) {
	loaders := map[string]func() (*Schema, error){
		"CII":           CII,
		"UBLInvoice":    UBLInvoice,
		"UBLCreditNote": UBLCreditNote,
	}
	for _, p := range Profiles {
		loaders["FacturX "+string(p)] = func() (*Schema, error) { return FacturX(p) }
	}
	for name, load := range loaders {
		s, err := load()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(s.elements) == 0 {
			t.Errorf("%s: no global elements", name)
		}
	}
	if _, err := FacturX("NOPE"); err == nil {
		t.Error("unknown profile accepted")
	}
}
