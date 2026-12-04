// Validates the golden submission documents against the Submission schema
// in api/openapi.yaml, so the spec and the documents the CLI produces
// cannot drift apart. Run from the repo root with ajv, ajv-formats and yaml
// installed (see the api job in ci.yaml).
import { readFileSync, readdirSync } from 'node:fs';
import Ajv2020 from 'ajv/dist/2020.js';
import addFormats from 'ajv-formats';
import { parse } from 'yaml';

const spec = parse(readFileSync('api/openapi.yaml', 'utf8'));
const ajv = new Ajv2020({ strict: false, allErrors: true });
addFormats(ajv);
// Register the components so '#/components/schemas/X' refs resolve.
ajv.addSchema({ $id: 'openapi', components: spec.components });
const validate = ajv.getSchema('openapi#/components/schemas/Submission');

const dir = 'pkg/schema/v1alpha1/schematest/payloads';
let failed = 0;
for (const name of readdirSync(dir).filter((n) => n.endsWith('.json')).sort()) {
  const doc = JSON.parse(readFileSync(`${dir}/${name}`, 'utf8'));
  if (validate(doc)) {
    console.log(`ok   ${name}`);
  } else {
    failed++;
    console.log(`FAIL ${name}`);
    for (const e of validate.errors) console.log(`     ${e.instancePath || '/'} ${e.message}`);
  }
}
process.exit(failed ? 1 : 0);
