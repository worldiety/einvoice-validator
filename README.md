# einvoice-validator

A validator for European electronic invoices (EN 16931) in the German
flavours **XRechnung** and **ZUGFeRD / Factur-X**, written in pure Go: no
Java, no Python, no JavaScript, no Rust, no cgo and no third-party Go
modules.

It replaces the usual Java tool chain (KoSIT validator, Mustang, veraPDF) by
executing the **official, unmodified validation artefacts** with its own
XPath 2.0 / XSLT 2.0 engine, XML Schema validator and PDF reader.

| Input | Checks |
|---|---|
| XRechnung 3.0 (UBL Invoice, UBL CreditNote, CII), incl. Extension and CVD | the KoSIT validator configuration 2026-08-31 exactly as the KoSIT validator runs it: scenario selection by `match` expression, XML Schema (UBL 2.1, UN/CEFACT CII D16B), CEN EN 16931 Schematron 1.3.16 and XRechnung Schematron 2.6.0, `customLevel` overrides, acceptance |
| EN 16931 CII and UBL (`urn:cen.eu:en16931:2017`) | the KoSIT scenarios "EN16931 (CII / UBL Invoice / UBL CreditNote)" |
| Factur-X / ZUGFeRD CII XML (MINIMUM, BASIC WL, BASIC, EN 16931, EXTENDED) | the XML Schema and the Schematron of the profile (Factur-X 1.09.2 / ZUGFeRD 2.5, as shipped by Mustang 2.26.0) |
| ZUGFeRD / Factur-X PDF | PDF/A-3b conformance (the 146 rules of the veraPDF PDF/A-3b profile, numbered as veraPDF numbers them), the embedded invoice (`factur-x.xml`, `zugferd-invoice.xml`, `xrechnung.xml`), its file specification, MIME type and `/AFRelationship`, the Factur-X XMP metadata and its PDF/A extension schema, the consistency of XMP profile and invoice profile, and the embedded XML with the rules of its profile (as Mustang does; an embedded XRechnung with the KoSIT XRechnung scenario) |

## Usage

### Library

```go
import einvoice "github.com/worldiety/einvoice-validator"

report, err := einvoice.Validate(ctx, data) // PDF or XML, detected from the content
// or einvoice.ValidatePDF(ctx, pdf), einvoice.ValidateXML(ctx, xml)
if err != nil {
	return err // a problem of the validator, not of the document
}
if !report.Valid() {
	for _, f := range report.Errors() {
		fmt.Println(f) // e.g. "error schematron BR-DE-15: [BR-DE-15] Das Element "Buyer reference" (BT-10) muss übermittelt werden. (line 2:1)"
	}
}
fmt.Println(report.RuleSet) // e.g. "EN16931 XRechnung (CII)" or "Factur-X 1.09.2 EN 16931"
```

A `Validator` (`einvoice.New(einvoice.Options{...})`) is safe for concurrent
use. The rule sets are compiled lazily on first use and shared; a typical
invoice validates in a few milliseconds.

A report is valid when no finding has severity `Error`. Findings carry their
source (`xml`, `schema`, `schematron`, `pdf`, `pdfa`, `facturx`), the rule
id, the message, the location (XPath or PDF object) and, for XML findings,
the line and column in the document.

### Command line

```sh
go install github.com/worldiety/einvoice-validator/cmd/einvoice-validate@latest
einvoice-validate invoice.xml rechnung.pdf
einvoice-validate -format json -min-severity warning invoice.xml
einvoice-validate -extract factur-x.xml rechnung.pdf   # write the embedded XML
einvoice-validate -versions
```

Exit status: `0` every document is valid, `1` at least one is invalid, `2`
usage error, unreadable file or internal error.

## How it works

```
                      ┌──────────────┐
 PDF ──► internal/pdf ┤ internal/pdfa│ PDF/A-3b rules (veraPDF profile numbering)
                      │ internal/    │ Factur-X container: attachment, XMP, profile
                      │ facturx      │
                      └──────┬───────┘
                             │ embedded XML
 XML ──► internal/dom ───────┴──► scenario / profile selection
                                   ├─► internal/xsd     XML Schema 1.0
                                   └─► internal/xslt    compiled Schematron (XSLT 2.0)
                                         └─ internal/xpath  XPath 2.0, exact decimals
```

- **Official artefacts, unchanged.** `rules/` vendors the KoSIT XRechnung
  validator configuration and the Factur-X rules byte for byte (see
  [rules/README.md](rules/README.md) for sources, checksums and licences).
  No business rule is translated to Go by hand: a new release of the rules
  needs new artefacts, not new code.
- **Saxon-compatible XPath and XSLT.** The engine reproduces the observable
  behaviour of Saxon-HE 12 where the rule sets depend on it: exact
  `xs:decimal` arithmetic with Saxon's division precision and rounding,
  double arithmetic and formatting, the untyped/numeric comparison of
  `UntypedNumericComparer`, the error handling of `and`/`or`, template
  priorities, `xsl:next-match`, temporary trees and the XSLT 3.0 patterns
  SchXslt emits.
- **Loud refusal.** Constructs outside the implemented XSLT subset are
  refused when a stylesheet is loaded; dynamic errors of the rules (for
  example `xs:decimal('1,5')`) are reported as errors, as the KoSIT
  validator rejects such documents.

## Verification

| What | Reference | Result |
|---|---|---|
| XPath/XSLT engine | Saxon-HE 12.10 reports of the CEN EN 16931 1.3.17 corpus of the [einvoice-validator](https://github.com/einvoice-validator/einvoice-validator) project (CII 832 cases, UBL 1687 cases: examples, VEFA unit tests, mutations, dynamic errors) | identical SVRL on all 2519 cases; a 210 case subset runs in every `go test` |
| KoSIT XRechnung configuration | the official XRechnung test suite 2026-08-31 (86 documents, vendored in `testdata/`) | all accepted with the expected scenario |
| SchXslt execution | cross-check of the KoSIT compilation (CEN 1.3.16) against the Saxon-verified ISO compilation (CEN 1.3.17) on the corpus | differences only where the rules changed between the releases |
| XML Schema validation | xmllint (libxml2 2.9.13) on 497 committed cases (corpus documents, synthetic e-invoices, mutations) and 2883 corpus documents during development | same verdict everywhere except 21 documented cases in which libxml2 departs from XML Schema 1.0 (`internal/xsd/testdata/disagreements.tsv`) |
| Factur-X / ZUGFeRD rules | the official ZUGFeRD 2.5.2 example XMLs of all profiles and the test files of the Mustang validator | MINIMUM to EXTENDED examples valid; verdicts as Mustang's own tests expect (`MUSTANG_REPO=… go test -run TestMustangResources`) |
| PDF/A-3b | the veraPDF test corpus (PDF/A-2b and PDF/A-3b, 988 files designed to pass or fail one clause each) and PDF/A-3b files produced by typst | all 612 fail files flagged (584 under their own clause, 28 only under a related clause), none of the 376 pass files flagged; 106 of the 146 rules are exercised by the corpus, all 146 by synthetic per-rule cases (133 fully, 13 partially implemented, see `internal/pdfa/coverage.go`) |

```sh
go test ./...                                   # everything that needs no external data
EINVOICE_REF_CORPUS=/path/to/einvoice-validator go test ./internal/xslt/   # the full Saxon oracle
go test ./internal/xsd -run TestXmllint         # compare with xmllint, if installed
VERAPDF_CORPUS=/path/to/veraPDF-corpus go test ./internal/pdfa -run TestVeraPDFCorpus
MUSTANG_REPO=/path/to/mustangproject go test -run TestMustangResources .
```

Java, xmllint and Saxon are never needed to build, run or test the
validator; the reference results are committed.

## Replacing KoSIT, Mustang and veraPDF in tests

A typical acceptance test that ran veraPDF, Mustang and the KoSIT validator
as external Java processes becomes a plain Go test:

```go
func TestInvoiceAcceptance(t *testing.T) {
	pdf, xrechnung := issueInvoice(t) // your code

	r, err := einvoice.ValidatePDF(t.Context(), pdf) // veraPDF + Mustang
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid() || r.PDF.PDFAPart != 3 || r.PDF.PDFAConformance != "B" {
		t.Fatalf("ZUGFeRD PDF rejected:\n%s", r)
	}

	x, err := einvoice.ValidateXML(t.Context(), xrechnung) // KoSIT
	if err != nil {
		t.Fatal(err)
	}
	if !x.Valid() || x.RuleSet != "EN16931 XRechnung (CII)" {
		t.Fatalf("XRechnung rejected:\n%s", x)
	}
}
```

`Report.Findings` lists warnings and information too, so a test can be as
strict as it wants (for example: fail on any finding).

Differences to the Java tools worth knowing:

- Only the current rule releases are embedded: XRechnung 3.0 (older
  XRechnung versions and ZUGFeRD 1.0 are reported as unsupported) and
  Factur-X 1.09.2 / ZUGFeRD 2.5.
- PDF/A errors make a PDF invalid (Mustang reports them but may still sum up
  a file as valid).
- Mustang's additional, non-normative checks (its own recalculation of the
  totals, XRechnung hints such as BR-DE-21 for ZUGFeRD files) are not
  reproduced.
- The PDF/A checks re-implement the veraPDF profile; their agreement with
  veraPDF was measured on the veraPDF corpus, not by running veraPDF.

## Licence

The Go code is licensed under the BSD 2-Clause licence (`LICENSE`). The
vendored rule artefacts and test data keep their own licences, see
[rules/README.md](rules/README.md) and the README files below `testdata/`.
