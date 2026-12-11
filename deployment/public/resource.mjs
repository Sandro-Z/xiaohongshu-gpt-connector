import { createServer } from 'node:http';
import { pathToFileURL } from 'node:url';
import { createRemoteJWKSet, errors, jwtVerify } from 'jose';

const metadataPaths = new Set([
  '/.well-known/oauth-protected-resource/mcp',
  '/.well-known/oauth-protected-resource',
]);
const authorizationPaths = new Set([
  '/.well-known/oauth-authorization-server/realms/xhs',
  '/.well-known/openid-configuration/realms/xhs',
  '/realms/xhs/.well-known/openid-configuration',
]);

export function resourceServer(origin, keys) {
  const resource = origin + '/mcp';
  const issuer = origin + '/realms/xhs';
  const metadata = origin + '/.well-known/oauth-protected-resource/mcp';
  const challenge = 'Bearer resource_metadata="' + metadata + '", scope="mcp"';
  const oidc = issuer + '/protocol/openid-connect';
  // Describe the flows and endpoints available through the public edge.
  const authorizationMetadata = {
    issuer, authorization_endpoint: oidc + '/auth', token_endpoint: oidc + '/token',
    revocation_endpoint: oidc + '/revoke', jwks_uri: oidc + '/certs',
    userinfo_endpoint: oidc + '/userinfo', end_session_endpoint: oidc + '/logout',
    scopes_supported: ['mcp', 'openid'], response_types_supported: ['code'],
    grant_types_supported: ['authorization_code', 'refresh_token'],
    code_challenge_methods_supported: ['S256'], subject_types_supported: ['public'],
    id_token_signing_alg_values_supported: ['RS256'],
    token_endpoint_auth_methods_supported: ['none', 'client_secret_basic', 'client_secret_post'],
  };

  return createServer(async (req, res) => {
    res.setHeader('Cache-Control', 'no-store');
    const finish = (status, error) => {
      if (status === 401 || status === 403 && error === 'insufficient_scope') {
        res.setHeader('WWW-Authenticate', challenge + (error ? ', error="' + error + '"' : ''));
      }
      res.statusCode = status;
      res.end();
    };
    if ((metadataPaths.has(req.url) || authorizationPaths.has(req.url)) &&
        (req.method === 'GET' || req.method === 'HEAD')) {
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify(authorizationPaths.has(req.url) ? authorizationMetadata : {
        resource, authorization_servers: [issuer],
        scopes_supported: ['mcp'], bearer_methods_supported: ['header'],
      }));
      return;
    }
    if (req.url !== '/verify' || req.method !== 'GET') return finish(404);
    if (req.headers.origin !== undefined && req.headers.origin !== origin) return finish(403);
    const auth = req.headers.authorization;
    if (auth === undefined) return finish(401);
    const bearer = /^Bearer ([A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)$/i.exec(auth);
    if (!bearer) return finish(401, 'invalid_token');

    try {
      const { payload } = await jwtVerify(bearer[1], keys, {
        algorithms: ['RS256'], issuer, audience: resource,
        requiredClaims: ['exp', 'iat', 'sub', 'azp'],
      });
      if (payload.typ !== 'Bearer' || typeof payload.sub !== 'string' || !payload.sub ||
          typeof payload.azp !== 'string' || !payload.azp) return finish(401, 'invalid_token');
      if (typeof payload.scope !== 'string' || !payload.scope.split(' ').includes('mcp')) {
        return finish(403, 'insufficient_scope');
      }
      return finish(204);
    } catch (err) {
      if (err instanceof errors.JOSEError && !(err instanceof errors.JWKSTimeout)) {
        return finish(401, 'invalid_token');
      }
      return finish(503);
    }
  });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const host = process.env.MCP_PUBLIC_HOST;
  if (!/^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/.test(host ?? '')) {
    throw new Error('MCP_PUBLIC_HOST must be a DNS hostname');
  }
  const jwks = new URL('http://identity:8080/realms/xhs/protocol/openid-connect/certs');
  resourceServer('https://' + host, createRemoteJWKSet(jwks)).listen(8080, '0.0.0.0');
}
