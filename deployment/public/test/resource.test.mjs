import assert from 'node:assert/strict';
import { after, before, test } from 'node:test';
import { generateKeyPair, SignJWT } from 'jose';
import { once } from 'node:events';
import { resourceServer } from '../resource.mjs';

const origin = 'https://mcp.example.org';
const issuer = origin + '/realms/xhs';
const resource = origin + '/mcp';
let server, base, keys;
before(async () => {
  keys = await generateKeyPair('RS256');
  server = resourceServer(origin, keys.publicKey).listen(0, '127.0.0.1');
  await once(server, 'listening');
  base = 'http://127.0.0.1:' + server.address().port;
});
after(() => server.close());

async function sign(overrides = {}, signer = keys.privateKey) {
  const now = Math.floor(Date.now() / 1000);
  return new SignJWT({ iss: issuer, aud: resource, typ: 'Bearer', scope: 'openid mcp',
    sub: 'owner', azp: 'ai-client', iat: now, exp: now + 300, ...overrides })
    .setProtectedHeader({ alg: 'RS256' }).sign(signer);
}

test('discovery and anonymous challenge identify the same canonical resource', async () => {
  const response = await fetch(base + '/verify');
  assert.equal(response.status, 401);
  assert.equal(response.headers.get('www-authenticate'), 'Bearer resource_metadata="' +
    origin + '/.well-known/oauth-protected-resource/mcp", scope="mcp"');
  for (const path of ['/.well-known/oauth-protected-resource/mcp', '/.well-known/oauth-protected-resource']) {
    const res = await fetch(base + path, { headers: { host: 'untrusted.example' } });
    assert.equal(res.status, 200);
    assert.deepEqual(await res.json(), { resource, authorization_servers: [issuer],
      scopes_supported: ['mcp'], bearer_methods_supported: ['header'] });
  }
});

test('accepts a signed access token only for the intended issuer, audience and scope', async () => {
  const cases = [
    [{}, 204], [{ aud: ['other', resource] }, 204], [{ iss: origin }, 401],
    [{ aud: 'different-api' }, 401], [{ exp: 1 }, 401], [{ exp: undefined }, 401],
    [{ nbf: Math.floor(Date.now() / 1000) + 300 }, 401], [{ sub: undefined }, 401],
    [{ azp: undefined }, 401], [{ typ: 'ID' }, 401], [{ typ: 'Refresh' }, 401],
    [{ scope: 'not-mcp' }, 403], [{ scope: undefined }, 403],
  ];
  for (const [payload, expected] of cases) {
    const res = await fetch(base + '/verify', { headers: { authorization: 'Bearer ' + await sign(payload) } });
    assert.equal(res.status, expected);
    if (expected === 403) assert.match(res.headers.get('www-authenticate'), /insufficient_scope/);
  }
});

test('authorization discovery publishes the configured registration and PKCE policy', async () => {
  for (const path of ['/.well-known/oauth-authorization-server/realms/xhs',
    '/.well-known/openid-configuration/realms/xhs', '/realms/xhs/.well-known/openid-configuration']) {
    const res = await fetch(base + path);
    assert.equal(res.status, 200);
    const info = await res.json();
    assert.equal(info.issuer, issuer);
    assert.equal(info.token_endpoint, issuer + '/protocol/openid-connect/token');
    assert.deepEqual(info.code_challenge_methods_supported, ['S256']);
    assert.equal(info.registration_endpoint, undefined);
  }
});

test('rejects forged signatures, non-bearer credentials and cross-origin browser requests', async () => {
  const other = await generateKeyPair('RS256');
  for (const authorization of ['Basic invalid', 'Bearer invalid', 'Bearer ' + await sign({}, other.privateKey)]) {
    assert.equal((await fetch(base + '/verify', { headers: { authorization } })).status, 401);
  }
  const authorization = 'Bearer ' + await sign();
  assert.equal((await fetch(base + '/verify', { headers: { authorization, origin } })).status, 204);
  assert.equal((await fetch(base + '/verify', { headers: {
    authorization, origin: 'https://other.example.org',
  } })).status, 403);
});
