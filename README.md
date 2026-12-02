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
| Factur-X / ZUGFeRD CII XML (MINIMUM, BASIC WL, BASIC, EN 16931, EXTENDED) | the XML Schema and the Schematron of the profile (Factur-X 1.09.2 / ZUGFeRD 2.5, as shipped by Mustang 2.26.0); for BASIC and EN 16931 also the CEN EN 16931 Schematron and, as information, the XRechnung Schematron, as Mustang does |
| ZUGFeRD / Factur-X PDF | PDF/A-3b conformance (the 146 rules of the veraPDF PDF/A-3b profile, numbered as veraPDF numbers them; PDF/A-4f is accepted but not checked), the embedded invoice (`factur-x.xml`, `zugferd-invoice.xml`, `xrechnung.xml`), its file specification, MIME type and `/AFRelationship`, the Factur-X XMP metadata and its PDF/A extension schema, the business rules for hybrid documents of the Factur-X specification (BR-HYBRID-02 to 15, BR-HYBRID-DE-01/02, BR-HYBRID-FR-01), supporting documents next to the invoice (PDF/A rules 6.8 and the file types of the specification), and the embedded XML with the rules of its profile (as Mustang does; an embedded XRechnung with the KoSIT XRechnung scenario) |
| every XML invoice with lines (CII and UBL) | Mustang's recalculation of the totals: each line from quantity, net price, basis quantity and its allowances and charges, the document level allowances and charges, the VAT per category and rate, prepaid and rounding amounts, compared with the stated amount due; and the totals of GROUP lines of sub invoice lines. Differences are warnings, as in Mustang |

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
invoice validates in a few milliseconds. The time grows linearly with the
number of invoice lines: on an Apple M-series laptop, an XRechnung CII
invoice with 10,000 lines takes about 1.7 seconds, a ZUGFeRD / Factur-X
PDF (EN 16931) with 10,000 lines about 2.5 seconds.

A report is valid when no finding has severity `Error`. Findings carry their
source (`xml`, `schema`, `schematron`, `calculation`, `pdf`, `pdfa`,
`facturx`), the rule id, the message, the location (XPath or PDF object) and, for XML findings,
the line and column in the document.

### Command line

```sh
go install github.com/worldiety/einvoice-validator/cmd/einvoice-validate@latest
einvoice-validate invoice.xml rechnung.pdf
einvoice-validate -format json -min-severity warning invoice.xml
einvoice-validate -extract factur-x.xml rechnung.pdf   # write the embedded XML
einvoice-validate -skip-calculation invoice.xml          # KoSIT findings only
einvoice-validate -german-pdfa-warnings rechnung.pdf     # BR-FX-DE-03, see below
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
                                   ├─► internal/xslt    compiled Schematron (XSLT 2.0)
                                   │     └─ internal/xpath  XPath 2.0, exact decimals
                                   └─► internal/calc    Mustang's recalculation of the totals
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
- **Mustang's arithmetic, ported.** `internal/calc` reproduces Mustang's
  importer and calculators (`ZUGFeRDInvoiceImporter`, `LineCalculator`,
  `TransactionCalculator`) with exact decimals and Mustang's rounding:
  line net amounts and the VAT per category and rate are rounded half up
  to two decimals, the amounts are compared as strings. It is the only
  check not driven by an official artefact, because Mustang's check is
  code, not a rule file.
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
| Recalculation of the totals | Mustang's own tests of its arithmetic check (`XMLValidatorTest`: wrong totals, rounding difference, line hierarchy, disabled check) | the same number of warnings as Mustang's tests expect in all 6 cases (`MUSTANG_REPO=… go test -run TestMustangArithmetics`); the 42 real-world wokoda invoices without warning, with Mustang's BR-DE-21 notice on the ZUGFeRD PDFs only |
| PDF/A-3b | the veraPDF test corpus (PDF/A-2b and PDF/A-3b, 988 files designed to pass or fail one clause each) and PDF/A-3b files produced by typst | all 612 fail files flagged (582 under their own clause, 30 only under a related clause), none of the 376 pass files flagged; all 146 rules are checked, 106 of them are exercised by the corpus and all 146 by synthetic per-rule cases; 142 behave as veraPDF implements them, 4 have one documented gap each (see below and `internal/pdfa/coverage.go`) |

```sh
go test ./...                                   # everything that needs no external data
EINVOICE_REF_CORPUS=/path/to/einvoice-validator go test ./internal/xslt/   # the full Saxon oracle
go test ./internal/xsd -run TestXmllint         # compare with xmllint, if installed
VERAPDF_CORPUS=/path/to/veraPDF-corpus go test ./internal/pdfa -run TestVeraPDFCorpus
MUSTANG_REPO=/path/to/mustangproject go test -run 'TestMustang' .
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
strict as it wants: for example, fail on every finding except the
information BR-DE-21, which Mustang and this validator report for every
ZUGFeRD BASIC or EN 16931 invoice that is not an XRechnung.

Differences to the Java tools worth knowing:

- Only the current rule releases are embedded: XRechnung 3.0 (older
  XRechnung versions and ZUGFeRD 1.0 are reported as unsupported) and
  Factur-X 1.09.2 / ZUGFeRD 2.5.
- The PDF container follows the business rules for hybrid documents of the
  Factur-X specification 1.07.2 (annex 3.d; the 1.09.2 specification is
  only available on request), which Mustang mostly does not check:
  an invoice between German parties must not use MINIMUM or BASIC WL unless
  it is an accounting aid with type code 751 (BR-HYBRID-DE-01/02, an error);
  the `/AFRelationship` of the invoice should follow the table of the
  specification, `Data` for MINIMUM and BASIC WL, `Alternative` for
  XRECHNUNG and for a seller in Germany (BR-HYBRID-11, a warning; Mustang
  writes exactly these values, some official ZUGFeRD 2.5.2 examples use
  `Data` instead); a DocumentFileName that differs from the attachment name
  is a warning (BR-HYBRID-14); two invoice files with different contents
  are an error. Supporting documents are allowed; one of a file type the
  specification does not list (PDF, TXT, GIF, TIFF, JPG, CSV, XML, JSON,
  XLSX, ODS; PNG is accepted, the specification names it as an example) is
  reported as information.
- Rule BR-FX-DE-03 makes PDF/A violations of an invoice between German
  parties mere warnings, because the embedded XML is the invoice.
  `Options.GermanPDFAWarnings` (`-german-pdfa-warnings`) applies it; by
  default PDF/A violations are errors, as veraPDF and Mustang report them.
- PDF/A errors make a PDF invalid (Mustang reports them but may still sum up
  a file as valid).
- The recalculation and the XRechnung notices follow Mustang, so they are
  stricter than the KoSIT validator: invoices that use the rounding
  tolerance of the CEN rules get a warning (8 of the 86 documents of the
  XRechnung test suite differ by one to three cents, and one uses the
  third-party payments of the XRechnung extension, which Mustang does not
  know). The documents stay valid; `Options.SkipCalculation` gives the
  KoSIT findings only.
- A standalone XML with the specification identifier
  `urn:cen.eu:en16931:2017` is validated as the KoSIT validator does (CEN
  rules only); the XML of a PDF with the Factur-X rules, as Mustang does.
- The French EXTENDED-CTC-FR profile and Order-X are not supported.
- The PDF/A checks follow the veraPDF profile and port veraPDF's
  implementation where the profile leaves room (its validation model, its
  fork of the Adobe XMP toolkit, its font, CMap and signature parsers);
  their agreement with veraPDF was measured on the veraPDF corpus, not by
  running veraPDF. All 146 rules are checked. Four have a gap:
  - 6.2.11.4.1-2, 6.2.11.5-1 and 6.2.11.8-1 (glyphs, widths, .notdef) are
    not checked for text in Type 0 fonts with a predefined CJK CMap, whose
    mapping data (74 Adobe CMap files) is not embedded; Identity-H and
    Identity-V are.
  - 6.6.2.1-4 (XMP well-formedness) does not decode packets in encodings
    Java offers beyond UTF-8/16/32, US-ASCII and ISO-8859-1 (EBCDIC,
    ISO-2022, UTF-7).
- Only PDF/A-3b is checked. A file that claims PDF/A-3a or 3u is checked
  against the 3b rules (veraPDF, and so Mustang, would apply the stricter
  rules of the claimed level); PDF/A-4f is accepted but not checked.

## Licence

The Go code is licensed under the BSD 2-Clause licence (`LICENSE`), except
for the files that port code or data of other projects. Each of them names
its origin and licence in its header (`SPDX-License-Identifier`); the
licence texts are in [`LICENSES/`](LICENSES):

| Files | Ported from | Licence |
|---|---|---|
| `internal/pdfa/`: `cff.go`, `cmap.go`, `fonts.go`, `glyphs.go`, `graphics.go`, `metadata.go`, `pkcs7.go`, `signatures.go`, `truetype.go`, `type1.go`, `vpfont.go`, `xmpschema.go`, `verapdftables.go` | veraPDF Parser, Library core and Validation, © veraPDF Consortium (dual-licensed GPLv3+ / MPLv2+) | MPL-2.0 |
| `internal/pdfa/`: `xmp.go`, `xmpxml.go`, the date parser in `xmpschema.go` | veraPDF's fork of the Adobe XMP Toolkit for Java, © Adobe Systems Incorporated, © veraPDF Consortium | BSD-3-Clause |
| `internal/pdfa/verapdftables.go`: the Adobe Glyph List | © Adobe | BSD-3-Clause (terms in the file) |
| `internal/pdfa/rules.go`: rule IDs, objects and descriptions | veraPDF validation profile PDF/A-3B, © veraPDF Consortium | CC BY 4.0 |
| `internal/calc/`: `calc.go`, `import.go` | Mustang (`LineCalculator`, `TransactionCalculator`, `ZUGFeRDInvoiceImporter`), Mustangproject, © 2014 Jochen Staerk | Apache-2.0 |

The MPL-2.0 is a copyleft on file level: modified versions of these files
must stay available under the MPL-2.0. It does not extend to other files and
does not restrict using the module, in proprietary software too. Whoever
distributes a binary that contains them must tell the recipients where the
source of these files is available (MPL-2.0, section 3.2), for example with
a link to this repository, and must pass on the notices of the BSD and
Apache licences; running the validator as a service is no distribution.
veraPDF's PKCS#7 reader, which `pkcs7.go` ports, is derived from the JDK's
`sun.security.pkcs.PKCS7`; for it the port relies on veraPDF's licence
statement.

The vendored rule artefacts and test data keep their own licences, see
[rules/README.md](rules/README.md) and the README files below `testdata/`.
