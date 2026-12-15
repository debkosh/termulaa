#!/usr/bin/env python3
"""Moves memd's machines, phones and notification channels to a relay.

    termulaa-relay user --data DIR list        # makes the empty database
    move.py MEMD_DB MEMD_ENV DIR

MEMD_DB is only read. MEMD_ENV is the file memd's settings are in; the key that
signs machines' tokens is worked out from it as memd does, so paired machines
stay paired. Every user comes along, as a machine's token names its owner and
the server keeps no list of them. Run it with both servers stopped.
"""
import hashlib
import hmac
import os
import sqlite3
import sys


def machines_key(env_file):
    env = {}
    with open(env_file) as f:
        for line in f:
            name, eq, value = line.strip().removeprefix("export ").partition("=")
            if eq and not name.startswith("#"):
                env[name] = value.strip().strip("\"'")
    if env.get("MEMD_RC_TOKEN_SECRET"):
        return hashlib.sha256(env["MEMD_RC_TOKEN_SECRET"].encode()).digest()
    secret = env.get("MEMD_SESSION_SECRET")
    if not secret:
        sys.exit(f"{env_file} has no MEMD_SESSION_SECRET")
    # HKDF-SHA256 with no salt, one block.
    prk = hmac.new(bytes(32), secret.encode(), hashlib.sha256).digest()
    return hmac.new(prk, b"memd-rc-token-v1\x01", hashlib.sha256).digest()


COPY = {
    "users": """SELECT id, username, username_norm, password_hash, display_name, disabled, created_at, updated_at,
                       password_changed_at, last_login_at, email, issuer, subject,
                       CASE WHEN provider_id != '' THEN 'main' ELSE '' END AS provider_id FROM memd.users""",
    "app_tokens": "SELECT id, user_id, token_hash, label, created_at, last_used_at, revoked_at FROM memd.app_tokens",
    "notify_channels": "SELECT id, user_id, name, token, token_hash, created_at FROM memd.notify_channels",
    "notify_messages": "SELECT seq, channel, id, time, message FROM memd.notify_messages",
}


def main():
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    memd_db, env_file, data = sys.argv[1:]
    key = machines_key(env_file)
    db = sqlite3.connect(f"file:{data}/relay.db?mode=rw", uri=True, isolation_level=None)
    db.execute("PRAGMA foreign_keys = ON")
    db.execute("ATTACH ? AS memd", (f"file:{memd_db}?mode=ro",))
    db.execute("BEGIN IMMEDIATE")
    if db.execute("SELECT count(*) FROM users").fetchone()[0]:
        sys.exit(f"{data}/relay.db has users already; start from an empty one")
    for table, select in COPY.items():
        columns = ", ".join(c[0] for c in db.execute(select + " LIMIT 0").description)
        moved = db.execute(f"INSERT INTO {table}({columns}) {select}").rowcount
        had = db.execute(f"SELECT count(*) FROM memd.{table}").fetchone()[0]
        if moved != had:
            sys.exit(f"{table}: {moved} of {had} moved; nothing was kept")
        print(f"{table}: {moved}")
    path = os.path.join(data, "machines.key")
    with open(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        f.write(key.hex() + "\n")
    db.execute("COMMIT")
    print("integrity:", db.execute("PRAGMA main.integrity_check").fetchone()[0])


main()
