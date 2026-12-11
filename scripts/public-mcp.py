"""Provision the public MCP deployment from the Docker host (Python 3.9+)."""
import argparse
import getpass
import json
import os
import re
import secrets
import sys
import tempfile
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import build_opener, HTTPRedirectHandler, ProxyHandler, Request


ROOT = Path(__file__).resolve().parents[1]
STATE = ROOT / "data" / "public"
ENV_FILE = STATE / "compose.env"
ADMIN_URL = "http://127.0.0.1:18081"
HOST = re.compile(r"(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?")


class SetupError(Exception):
    pass


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


# Provisioning credentials must stay on the host, even with proxy env vars set.
opener = build_opener(ProxyHandler({}), NoRedirect())


def initialize(args):
    host = args.host.lower()
    if not HOST.fullmatch(host) or len(host) > 253:
        raise SetupError("Supply a DNS hostname without a scheme, port or path.")
    STATE.mkdir(parents=True, exist_ok=True, mode=0o700)
    config = dict(MCP_PUBLIC_HOST=host, MCP_DB_PASSWORD=secrets.token_urlsafe(48),
                  MCP_ADMIN_PASSWORD=secrets.token_urlsafe(48))
    # Exclusive creation preserves existing database and bootstrap passwords.
    with open(ENV_FILE, "x", encoding="ascii", opener=private_file) as f:
        for key, value in config.items():
            f.write(f"{key}={value}\n")
    print("Created data/public/compose.env. Start the public Compose stack.")


def private_file(path, flags):
    return os.open(path, flags, 0o600)


def api(path, *, method="GET", token=None, body=None, form=None):
    headers = {"Accept": "application/json"}
    data = None
    if token:
        headers["Authorization"] = "Bearer " + token
    if body is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(body).encode()
    if form is not None:
        headers["Content-Type"] = "application/x-www-form-urlencoded"
        data = urlencode(form).encode()
    with opener.open(Request(ADMIN_URL + path, data=data, headers=headers, method=method),
                     timeout=15) as response:
        raw = response.read()
        return json.loads(raw) if raw else None


def admin_token():
    cfg = dict(line.split("=", 1) for line in ENV_FILE.read_text(encoding="ascii").splitlines())
    return api("/realms/master/protocol/openid-connect/token", method="POST", form={
        "client_id": "admin-cli", "grant_type": "password", "username": "mcp-admin",
        "password": cfg["MCP_ADMIN_PASSWORD"],
    })["access_token"]


def set_owner(args):
    token = admin_token()
    users = "/admin/realms/xhs/users"
    existing = api(users + "?username=owner&exact=true", token=token)
    password = getpass.getpass("Choose the OAuth login password for owner: ")
    if len(password) < 12 or password != getpass.getpass("Repeat password: "):
        raise SetupError("Passwords must match and contain at least 12 characters.")
    credential = {"type": "password", "temporary": False, "value": password}
    if existing:
        api(users + "/" + existing[0]["id"] + "/reset-password", method="PUT",
            token=token, body=credential)
    else:
        api(users, method="POST", token=token, body={
            "username": "owner", "enabled": True, "firstName": "MCP", "lastName": "Owner",
            "email": args.email, "credentials": [credential],
        })
    print("The owner login is ready.")


def validate_redirect(uri):
    parts = urlsplit(uri)
    if (not parts.hostname or parts.username is not None or parts.password is not None
            or "#" in uri or "*" in uri or "\\" in uri
            or any(ord(c) < 33 or ord(c) > 126 for c in uri)):
        raise SetupError("Use an exact redirect URI without credentials, fragments or wildcards.")
    if parts.scheme != "https" and not (
        parts.scheme == "http" and parts.hostname in ("127.0.0.1", "::1", "localhost")
    ):
        raise SetupError("Redirects require HTTPS or a loopback HTTP address.")
    # urlsplit checks ports lazily.
    if parts.port == 0:
        raise SetupError("Invalid redirect port.")


def add_client(args):
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}", args.client_id):
        raise SetupError("Use letters, numbers, underscores or hyphens in the client ID.")
    for uri in args.redirect:
        validate_redirect(uri)
    token = admin_token()
    clients = "/admin/realms/xhs/clients"
    config = {
        "clientId": args.client_id, "protocol": "openid-connect",
        "publicClient": not args.confidential, "consentRequired": True,
        "standardFlowEnabled": True, "directAccessGrantsEnabled": False,
        "serviceAccountsEnabled": False, "implicitFlowEnabled": False,
        "redirectUris": args.redirect, "webOrigins": [], "fullScopeAllowed": False,
        "defaultClientScopes": ["mcp"], "optionalClientScopes": [],
        "attributes": {"pkce.code.challenge.method": "S256"},
    }
    if args.confidential:
        config["clientAuthenticatorType"] = "client-secret"
    found = api(clients + "?" + urlencode({"clientId": args.client_id}), token=token)
    if found:
        old = api(clients + "/" + found[0]["id"], token=token)
        fields = ("publicClient", "consentRequired", "standardFlowEnabled",
                  "directAccessGrantsEnabled", "serviceAccountsEnabled", "implicitFlowEnabled")
        if (any(old.get(k) != config[k] for k in fields)
                or set(old.get("redirectUris", [])) != set(args.redirect)
                or "mcp" not in old.get("defaultClientScopes", [])
                or old.get("attributes", {}).get("pkce.code.challenge.method") != "S256"):
            raise SetupError("This client ID already has different settings. Choose another ID.")
    else:
        api(clients, method="POST", token=token, body=config)
    if args.confidential:
        found = api(clients + "?" + urlencode({"clientId": args.client_id}), token=token)
        secret = api(clients + "/" + found[0]["id"] + "/client-secret", token=token)["value"]
        target = STATE / ("client-" + args.client_id + ".secret")
        with tempfile.NamedTemporaryFile(mode="w", dir=STATE, delete=False, encoding="ascii") as f:
            f.write(secret)
        os.replace(f.name, target)
        print("The client secret is in data/public/" + target.name + ".")
    else:
        print("Public PKCE client is ready.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    init = commands.add_parser("init", help="generate local deployment credentials once")
    init.add_argument("host")
    init.set_defaults(run=initialize)
    owner = commands.add_parser("set-owner", help="create owner or reset its login password")
    owner.add_argument("--email", required=True, help="email for the initial owner profile")
    owner.set_defaults(run=set_owner)
    client = commands.add_parser("add-client", help="register one AI service")
    client.add_argument("client_id")
    client.add_argument("redirect", nargs="+", help="exact redirect URI(s) from the AI service")
    client.add_argument("--confidential", action="store_true", help="issue a client secret")
    client.set_defaults(run=add_client)
    args = parser.parse_args()
    try:
        args.run(args)
    except SetupError as exc:
        sys.exit(str(exc))
    except FileExistsError:
        sys.exit("Configuration already exists. Reuse data/public/compose.env.")
    except HTTPError as exc:
        sys.exit(f"Identity service returned HTTP {exc.code}. Check setup and client ID.")
    except (URLError, TimeoutError, ConnectionError):
        sys.exit("Identity service unavailable. Check the Compose stack and retry.")
    except (OSError, ValueError, KeyError):
        sys.exit("Check local state, argument formats and identity service configuration.")


if __name__ == "__main__":
    main()
