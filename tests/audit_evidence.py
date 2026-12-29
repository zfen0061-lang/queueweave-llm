"""Offline, independent audit of the recorded experiment counts. Python 3.10+."""
import csv
import hashlib
import json
from collections import defaultdict
from pathlib import Path
from statistics import median, median_low
from fractions import Fraction

ROOT = Path(__file__).resolve().parents[1]
EVIDENCE = ROOT / "evidence"
RAW = ROOT / "internal" / "arrival" / "data"
HASHES = {
    "code.csv": "b054ff539c8bf368257e496635dfc11deaf1f3828d3db30ea661dbf5c6971c80",
    "conv.csv": "2b015af2d71bef9a747d505f89619474af7ed5b77dbcd00e39eab6d265ec24d3",
    "later-code.csv": "65125190099c8b6fd8dad292d86d80ec182d50c287657f0b53f94d232b403fca",
    "later-conv.csv": "4a61c0d5cc5e0bc166cf696f34487d8ce9b87fe8da639a7aba66e4485d4ec85b",
}
COUNTS = ["arrivals", "completed", "rejected", "timed_out", "slo_hits"]


def check_source():
    history = defaultdict(list)
    selected = []
    later = []
    for name, digest in HASHES.items():
        data = (RAW / name).read_bytes().replace(b"\r\n", b"\n")
        assert hashlib.sha256(data).hexdigest() == digest, name
        tenant = "chat" if name.endswith("conv.csv") else "code"
        for stamp, context, generated in list(csv.reader(data.decode().splitlines()))[1:]:
            assert stamp.startswith("2023-11-16 ")
            clock = stamp[11:]
            assert "18:17:04" <= clock < "18:35:04"
            assert (clock >= "18:27:04") == name.startswith("later-")
            if clock < "18:19:04":
                history[tenant].append(int(generated))
            else:
                dest = selected if clock < "18:27:04" else later
                dest.append((stamp, tenant, int(context), int(generated)))
    estimates = {k: median_low(v) for k, v in history.items()}
    assert estimates == {"code": 13, "chat": 217}
    assert median_low(history["code"] + history["chat"]) == 183
    assert (len(selected), len(later)) == (3784, 3921)
    # Independently reconstruct the selection window, including key order in Go JSON.
    rows = []
    idx = defaultdict(int)
    for stamp, tenant, ctx, out in sorted(selected, key=lambda v: v[0]):
        minutes = int(stamp[14:16]) - 19
        at = minutes * 60000 + (int(stamp[17:19])-4)*1000 + int(stamp[20:23])
        p = 12 + (ctx + 63)//64
        idx[tenant] += 1
        key = ("K" if tenant == "code" else "C") + f"-{idx[tenant]:04}"
        rows.append(dict(id=key, tenant=tenant, at_ms=at, cost=(p+8*estimates[tenant]+9)//10,
                         service_ms=p+8*out, first_ms=p+8, deadline_ms=0))
    wire = json.dumps(rows, separators=(",", ":")).encode()
    return hashlib.sha256(wire).hexdigest()


def groups(name, count):
    records = defaultdict(dict)
    with (EVIDENCE / name).open(encoding="utf-8-sig", newline="") as f:
        raw = list(csv.DictReader(f))
    assert len(raw) == count
    for row in raw:
        key = (row["scenario"], int(row["seed"] or -1), int(row["workers"]))
        for field in COUNTS:
            row[field] = int(row[field])
        r = records[key]
        label = row["policy"], row["cohort"]
        assert label not in r and row["arrivals"] > 0
        assert row["completed"] + row["rejected"] + row["timed_out"] == row["arrivals"]
        assert 0 <= row["slo_hits"] <= row["completed"]
        assert (row["completed"] == 0) == (row["ttft_p95_ms"] == "")
        r[label] = row
    for key, r in records.items():
        assert len({x["trace_sha256"] for x in r.values()}) == 1
        for policy in ("fifo", "rr", "drr"):
            total = r[policy, "all"]
            for field in COUNTS:
                assert total[field] == sum(row[field] for (p, c), row in r.items()
                                           if p == policy and c != "all")
    return records


def main():
    assert __debug__, "Run without -O"
    digest = check_source()
    public = groups("azure.csv", 135)
    assert len(public) == 15
    for w in (4, 8, 12, 16, 24):
        reference = public["azure", -1, w]
        assert reference["fifo", "all"]["trace_sha256"] == digest
        for variant in ("azure-pooled", "azure-oracle"):
            other = public[variant, -1, w]
            for key, base in reference.items():
                if key[0] != "drr":
                    assert all(base[k] == other[key][k] for k in COUNTS + ["ttft_p95_ms"])
    audit = groups("paired.csv", 1536)
    assert len(audit) == 128
    for scenario, expected in {
        "burst": (32, 0, 0, 73.49, 784.5), "steady": (0, 32, 0, 0, 0),
        "deadline": (32, 0, 0, 31.58, -41), "skew": (3, 2, 27, -4.17, 449.5)
    }.items():
        rates, p95 = [], []
        for seed in range(32):
            r = audit[scenario, seed, 4]
            a, b = r["drr", "all"], r["fifo", "all"]
            assert a["arrivals"] == b["arrivals"]
            rates.append(Fraction(100*(a["slo_hits"]-b["slo_hits"]), a["arrivals"]))
            p95.append(int(a["ttft_p95_ms"])-int(b["ttft_p95_ms"]))
        observed = (sum(x>0 for x in rates), rates.count(0), sum(x<0 for x in rates),
                    round(float(median(rates)),2), median(p95))
        assert observed == expected, (scenario, observed)
    print("PASS | 4 source excerpts | 1,671 cohort records | 128 synthetic pairs per policy")
    print("Independent selection trace SHA-256", digest)


if __name__ == "__main__":
    main()
