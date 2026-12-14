#!/usr/bin/env node
// Validates spec/ with a non-Go validator, the way an implementer in another language would.
// Usage: node spec-ajv.cjs <repo-root> <node_modules containing ajv 8>
const fs = require("fs"), path = require("path");
const [root, mods] = process.argv.slice(2);
const Ajv2020 = require(path.resolve(mods, "ajv/dist/2020")).default;
const ajv = new Ajv2020({ strict: false, allErrors: true, validateFormats: false });
const walk = (d) => fs.readdirSync(d, { withFileTypes: true }).flatMap((e) => e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)]);
const files = walk(path.join(root, "spec")).filter((f) => f.endsWith(".json"));
const schemas = files.filter((f) => f.endsWith(".schema.json"));
let bad = 0, examples = 0, fixtures = 0;
const invalid = (f, reason) => { bad++; console.log("INVALID schema", path.relative(root, f), reason); };
const loaded = [];
for (const f of schemas) {
  const s = JSON.parse(fs.readFileSync(f, "utf8"));
  if (s === null || typeof s !== "object" || Array.isArray(s) || typeof s.$id !== "string" || s.$id === "") {
    invalid(f, "is not an object with a $id");
    continue;
  }
  ajv.addSchema(s);
  loaded.push([f, s.$id]);
}
// Compile every schema, so that a broken schema with no example still fails.
for (const [f, id] of loaded) {
  try {
    const validate = ajv.getSchema(id);
    if (typeof validate !== "function" || validate.$async) invalid(f, "does not compile to a synchronous validator");
  } catch (e) {
    invalid(f, e.message);
  }
}
for (const f of files) {
  const rel = path.relative(root, f).split(path.sep).join("/");
  const m = rel.match(/^spec\/([^/]+)\/v1\/examples\/([^/]+)\//);
  const isFixture = /^spec\/[^/]+\/v1\/fixtures\//.test(rel);
  if (!m && !isFixture) continue;
  const id = m ? `urn:openplexer:spec:${m[1]}:v1:${m[2]}` : "urn:openplexer:spec:fixture-file";
  const ok = ajv.validate(id, JSON.parse(fs.readFileSync(f, "utf8")));
  m ? examples++ : fixtures++;
  if (ok !== true) { bad++; console.log("INVALID", path.relative(root, f), ajv.errorsText()); }
}
console.log(`schemas=${schemas.length} examples=${examples} fixtures=${fixtures} invalid=${bad}`);
process.exit(bad ? 1 : 0);
