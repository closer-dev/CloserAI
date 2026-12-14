"""Compare a journal CSV and provider CSV offline. No adjustments are posted."""
import argparse
import csv
from decimal import Decimal
import json
from pathlib import Path


def read(path):
    rows, duplicates = {}, set()
    with path.open(encoding="utf-8-sig", newline="") as stream:
        for r in csv.DictReader(stream):
            key = r["request_id"].strip()
            if not key or r["currency"] != "RUB":
                raise ValueError("request_id and RUB currency are required")
            if key in rows:
                duplicates.add(key)
            rows[key] = Decimal(r["cost"]) if r["cost"] else None
            if rows[key] is not None and not rows[key].is_finite():
                raise ValueError("non-finite cost")
    return rows, duplicates


def compare(journal, provider):
    a, da = read(journal)
    b, db = read(provider)
    shared = (a.keys() & b.keys()) - da - db
    known = {k for k in shared if None not in (a[k], b[k])}
    delta = {k: str(b[k] - a[k]) for k in sorted(known) if a[k] != b[k]}
    return dict(matches=len(known) - len(delta), missing_provider=sorted(a.keys() - b.keys()),
                missing_journal=sorted(b.keys() - a.keys()), unknown=sorted(shared-known),
                duplicate_journal=sorted(da), duplicate_provider=sorted(db), provider_minus_journal=delta)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("journal", type=Path)
    cli.add_argument("provider", type=Path)
    args = cli.parse_args()
    print(json.dumps(compare(args.journal, args.provider), indent=2))
