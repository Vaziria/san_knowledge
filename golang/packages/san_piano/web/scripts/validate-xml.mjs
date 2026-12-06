// Validates XML files against an XML schema with xmllint (libxml2, as
// WebAssembly), offline. Used by score/schema_test.go.
//
//   node scripts/validate-xml.mjs <schema.xsd> <file.xml>...
//
// Files the schema imports (xml.xsd, xlink.xsd) are loaded from the schema's
// folder. Prints "valid: N files", or the errors and exits 1.
import { validateXML } from 'xmllint-wasm';
import fs from 'node:fs';
import path from 'node:path';

const [schemaPath, ...files] = process.argv.slice(2);
if (!schemaPath || files.length === 0) {
  console.error('usage: node scripts/validate-xml.mjs <schema.xsd> <file.xml>...');
  process.exit(2);
}
const dir = path.dirname(schemaPath);
const preload = fs
  .readdirSync(dir)
  .filter((f) => f.endsWith('.xsd') && f !== path.basename(schemaPath))
  .map((f) => ({ fileName: f, contents: fs.readFileSync(path.join(dir, f), 'utf8') }));
const result = await validateXML({
  xml: files.map((f) => ({ fileName: path.basename(f), contents: fs.readFileSync(f, 'utf8') })),
  schema: { fileName: path.basename(schemaPath), contents: fs.readFileSync(schemaPath, 'utf8') },
  preload,
  maxMemoryPages: 4096,
});
if (result.valid) {
  console.log(`valid: ${files.length} files`);
} else {
  for (const e of result.errors) console.error(e.rawMessage);
  process.exit(1);
}
