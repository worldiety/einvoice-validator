// Package pdf is a bounded, read-only PDF parser for validation.
//
// It reads the file header, classic cross-reference tables,
// cross-reference streams, hybrid files and incremental updates (Prev
// chains, with loop detection), object streams and all object types.
// Objects are loaded lazily through [Document.Get] and [Document.Resolve].
// Stream data can be decoded with FlateDecode (with PNG and TIFF
// predictors), LZWDecode, ASCIIHexDecode, ASCII85Decode and
// RunLengthDecode; image filters are recognised but not decoded.
//
// Besides the object model, the parser keeps the low-level syntax facts
// PDF/A validation needs: header offset and binary comment, bytes after the
// last %%EOF, the layout of xref keywords, object headers and stream
// keywords, the real length of stream data compared with /Length, and the
// raw form of hexadecimal strings.
//
// If the cross-reference information is unusable the object table is
// reconstructed by scanning the file for "n g obj" headers; this and other
// recoverable problems are available from [Document.Findings] with
// source [report.SourcePDF] and the rule IDs
//
//	PDF-XREF    broken cross-reference data, repaired by scanning
//	PDF-OBJECT  an object that cannot be read
//	PDF-SYNTAX  malformed syntax that could be recovered
//	PDF-STREAM  stream data that cannot be decoded
//	PDF-TREE    loops in name or number trees
//	PDF-PAGES   loops in the page tree
//	PDF-LIMIT   a resource limit was reached
//
// All traversals are bounded by [Limits]; malformed input never panics.
package pdf
