# Vendored rule artefacts

The validator executes the official, unmodified validation artefacts. They
are embedded into the binary from this directory (`rules.go`). No file below
`kosit/` or `facturx/` is edited; paths are the upstream ones.

## `kosit/` – XRechnung 3.0.2 validator configuration 2026-08-31

| | |
|---|---|
| Publisher | Koordinierungsstelle für IT-Standards (KoSIT) |
| Source | <https://github.com/itplr-kosit/validator-configuration-xrechnung/releases/download/v2026-08-31/xrechnung-3.0.2-validator-configuration-2026-08-31.zip> |
| SHA-256 of the archive | `2530cd107c414511c5d0462ec10f886910395abfca820db82e83d70bf01221a8` |
| Contents | CEN EN 16931 Schematron 1.3.16 (UBL, CII) and XRechnung Schematron 2.6.0 compiled to XSLT 2.0 by SchXslt, UN/CEFACT CII D16B and OASIS UBL 2.1 schemas, the scenarios |
| Licence | Apache License 2.0 (`kosit/LICENSE`); the CEN rules are licensed under the EUPL 1.2 (`kosit/LICENSE-EUPL-1.2.txt`); the UBL schemas are © OASIS, the CII schemas © UN/CEFACT |

Only the files the scenarios use for UBL Invoice, UBL CreditNote and CII are
copied: `scenarios.xml`, `resources/cii/16b/`, `resources/ubl/2.1/xsl/`,
`resources/ubl/2.1/xsd/common/`, the Invoice and CreditNote main documents
of `resources/ubl/2.1/xsd/maindoc/` and `resources/xrechnung/3.0.2/xsl/`.

## `facturx/` – Factur-X 1.09.2 / ZUGFeRD 2.5 rules

| | |
|---|---|
| Publisher | FeRD / FNFE-MPE, as redistributed by the Mustang project |
| Source | `org.mustangproject:validator:2.26.0`, <https://repo1.maven.org/maven2/org/mustangproject/validator/2.26.0/validator-2.26.0.jar> |
| SHA-256 of the jar | `5eb01741d59ed942812bc338ca0b2a4803c9a61469976e53264054611a49a250` |
| Contents | `xslt/ZF_250/`: the compiled Schematron of the five Factur-X profiles (MINIMUM, BASIC WL, BASIC, EN 16931, EXTENDED) with their code lists; `schema/ZF_250/`: the XML schemas of the profiles |
| Licence | Apache License 2.0 (`facturx/LICENSE`, the licence of the Mustang project) with the attribution notices of `facturx/NOTICE`; the jar contains neither file, both are unchanged from the Mustang repository at tag `core-2.26.0` (<https://github.com/ZUGFeRD/mustangproject/tree/core-2.26.0>) |

## Updating

`internal/cmd/rulesync` downloads a release, checks its SHA-256 and writes
exactly the subset described above (the licence and notice files are kept;
on an update of the Mustang jar, take `LICENSE` and `NOTICE` from the
matching tag of the Mustang repository):

```sh
go run ./internal/cmd/rulesync \
  -kosit <URL of the configuration zip> -kosit-sha256 <SHA-256> \
  -mustang <URL of the Mustang validator jar> -mustang-sha256 <SHA-256>
```

Run with the URLs and checksums above, it reproduces this directory byte for
byte. After an update, adjust the versions in `rules.go` and this file; the
tests (XRechnung test suite under `testdata/`) must still pass.
