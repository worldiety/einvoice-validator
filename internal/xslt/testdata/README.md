# Saxon-HE oracle subset

`saxon-oracle-cen-cii.zip` holds a subset of the test corpus of the
einvoice-validator reference project
(<https://github.com/einvoice-validator/einvoice-validator>, commit
`11082e2cf52c41b3a458d4a4e16a40b9e2308c36`), unmodified, at its upstream paths:

- `artefacts/cen-en16931-cii-1.3.17/`: the compiled CEN EN 16931 CII 1.3.17
  stylesheet and the official CII examples (EUPL 1.2, `LICENSE.txt`);
- `corpus/cen-en16931-cii-1.3.17/`: the VEFA unit test documents, the mutation
  cases of the categories booleans, dates, decimals, rounding and totals, every
  case on which Saxon-HE stops with a dynamic error, and for each the report of
  Saxon-HE 12.10 in canonical form (`golden/`). Mutation cases and goldens are
  MIT licensed (`LICENSE`); documents derived from the official examples share
  their licence.

`TestSaxonOracle` runs the stylesheet with this engine on every case and
requires the identical report. With `EINVOICE_REF_CORPUS` pointing to a
checkout of the reference project, it runs the complete CII and UBL corpora
(2519 cases) instead.
