package einvoice

import (
	"context"
	"errors"
)

// ValidatePDF validates a ZUGFeRD / Factur-X PDF.
func (v *Validator) ValidatePDF(ctx context.Context, data []byte) (*Report, error) {
	return nil, errors.New("einvoice: PDF validation is not wired yet")
}
