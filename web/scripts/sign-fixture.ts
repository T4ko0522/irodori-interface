import { importCredential, signRequest } from '../src/lib/auth.ts';
let input = '';
for await (const chunk of process.stdin) input += chunk;
const data = JSON.parse(input);
const credential = await importCredential(data.key_id, data.private_pem);
const headers = await signRequest(credential, new URL(data.url), data.method, data.body, {
  now: data.now,
  nonce: data.nonce,
  idempotencyKey: data.idempotency_key,
});
process.stdout.write(JSON.stringify(Object.fromEntries(headers)));
