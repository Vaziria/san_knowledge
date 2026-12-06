The MusicXML 4.0 schemas, from https://github.com/w3c/musicxml/tree/v4.0/schema
(musicxml.xsd, xlink.xsd, xml.xsd, container.xsd), (c) the Contributors to the
MusicXML Specification, published by the W3C Music Notation Community Group
under the W3C Community Final Specification Agreement.

One change: musicxml.xsd imports xml.xsd and xlink.xsd from these local files
instead of http://www.musicxml.org/xsd/, so the check runs offline.

schema_test.go validates San Piano's MusicXML and .mxl container against them
with xmllint (web/scripts/validate-xml.mjs, xmllint-wasm).
