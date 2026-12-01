# Test data of `internal/xsd`

| path | content | origin and licence |
|---|---|---|
| `corpus/xr-*.xml` | instances of the XRechnung test suite, unmodified (prefix `xr-` added to the file name) | KoSIT, XRechnung Test Suite (`instances/standard`, `extension`, `technical-cases`), Apache License 2.0 |
| `corpus/cen-*.xml` | examples and test files of the CEN EN 16931 validation artefacts 1.3.17, unmodified (prefix `cen-` added) | CEN/TC 434, <https://github.com/ConnectingEurope/eInvoicing-EN16931>, European Union Public Licence 1.2 |
| `docs/ubl-signed.xml` | a UBL invoice with extension content, an enveloped XAdES signature and values of the built-in types the UBL schemas use | written for this package, no real data |
| `docs/fx-minimum.xml` | a Factur-X MINIMUM invoice | written for this package, no real data |
| `synthetic/` | `syn.xsd` (with `other.xsd`, `included.xsd`) and `syn.xml`: the XML Schema constructs the e-invoice schemas do not use | written for this package |
| `cases.tsv` | edits of the documents above (one test case per line, see the header) | written for this package |
| `expected.tsv` | the verdict and messages of xmllint (libxml2 2.9.13) for every case | generated, see below |
| `disagreements.tsv` | the cases where this package differs from xmllint, with the reason | written for this package |

The cases are: every document of `corpus/` and `docs/` against the schema
its document element selects (CII documents also against the five Factur-X
profiles), `synthetic/syn.xml`, and every line of `cases.tsv`.

`go test ./internal/xsd -run TestGolden` compares the verdicts of this
package with `expected.tsv` and needs no external tool. With xmllint
installed, `go test ./internal/xsd -run TestXmllint` checks `expected.tsv`
against xmllint, and `-update-golden` rewrites it.
