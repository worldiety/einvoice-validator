// Package rules embeds the official validation artefacts executed by the
// validator. See README.md for their provenance and licences.
package rules

import "embed"

// FS holds the vendored artefacts below kosit/ and facturx/.
//
//go:embed kosit facturx
var FS embed.FS

// Versions of the embedded artefacts.
const (
	KoSITConfiguration  = "xrechnung-3.0.2-validator-configuration-2026-08-31"
	XRechnung           = "3.0.2"
	XRechnungSchematron = "2.6.0"
	CEN                 = "1.3.16"
	FacturX             = "1.09.2"
	Mustang             = "2.26.0"
)
