#!/usr/bin/env python3
"""Regenerate testdata/golden/ by running the ORIGINAL Python crawlers
(btc_crawler.py / eth_crawler.py) against the made-up chains in
internal/mockchain. The Go tests then require byte-identical output.

    python3 scripts/parity.py /path/to/btc_crawler.py /path/to/eth_crawler.py

Needs Go and a Python with `requests`.
"""
import hashlib, os, shutil, subprocess, sys, time, urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TD = os.path.join(ROOT, "testdata")
BTC_PORT, ETH_PORT = 18555, 18556


def scenarios():
    for line in open(os.path.join(TD, "scenarios.txt")):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        name, chain, args = (p.strip() for p in line.split("|"))
        args = args.replace("BTC_SEED_TX", hashlib.sha256(b"btc-1").hexdigest())
        yield name, chain, args.split()


def main():
    btc_py, eth_py = (os.path.abspath(p) for p in sys.argv[1:3])
    import tempfile
    exe = os.path.join(tempfile.mkdtemp(), "mockchain")
    subprocess.check_call(["go", "build", "-o", exe, "./internal/mockchain/server"], cwd=ROOT)
    server = subprocess.Popen([exe, "-btc", f"127.0.0.1:{BTC_PORT}", "-eth", f"127.0.0.1:{ETH_PORT}"])
    try:
        for _ in range(120):
            try:
                urllib.request.urlopen(f"http://127.0.0.1:{BTC_PORT}/api/address/x", timeout=1)
                break
            except Exception:
                time.sleep(0.5)
        golden = os.path.join(TD, "golden")
        shutil.rmtree(golden, ignore_errors=True)
        for name, chain, args in scenarios():
            d = os.path.join(golden, name)
            os.makedirs(d)
            for f in ("labels_btc.csv", "labels_eth.csv"):
                shutil.copy(os.path.join(TD, f), d)
            script = btc_py if chain == "btc" else eth_py
            base = f"http://127.0.0.1:{BTC_PORT}/api" if chain == "btc" else f"http://127.0.0.1:{ETH_PORT}/v2/api"
            code = ("import sys; sys.path.insert(0, %r); import %s as m; m.API_BASE = %r; "
                    "sys.argv = [%r] + %r; m.main()") % (os.path.dirname(script), os.path.basename(script)[:-3],
                                                         base, os.path.basename(script), args)
            with open(os.path.join(d, "stdout.txt"), "w") as out, open(os.path.join(d, "stderr.txt"), "w") as err:
                rc = subprocess.call([sys.executable, "-I", "-c", code], cwd=d, stdout=out, stderr=err)
            for f in ("labels_btc.csv", "labels_eth.csv"):
                os.remove(os.path.join(d, f))
            print(f"{name}: exit {rc}, files {sorted(os.listdir(d))}")
    finally:
        server.terminate()
        server.wait()


if __name__ == "__main__":
    main()
