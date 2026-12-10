"""Next Agent responses shared by isolated process probes."""

import hashlib
import subprocess


ECHO_ADDRESS = "198.51.100.10"
RATE_VERSION = hashlib.sha256(b'{"0":"1"}').hexdigest()


def setup_loopback():
    subprocess.run(["ip", "link", "set", "lo", "up"], check=True, capture_output=True)
    subprocess.run(["ip", "address", "replace", f"{ECHO_ADDRESS}/32", "dev", "lo"],
                   check=True, capture_output=True)


def control_response(path, payload, nodes, machine_id):
    if path == "/api/v2/server/handshake":
        if payload.get("traffic_accounting") != "scoped-v3":
            raise ValueError("unexpected traffic accounting")
        return {"traffic_accounting": "scoped-v3", "websocket": {"enabled": False},
                "realtime": {"version": 1, "traffic_ack": True}, "host_monitoring": False,
                "log_policy": {"version": 1, "disabled": False},
                "settings": {"push_interval": 5, "pull_interval": 1}}
    if path in ("/api/v2/server/machine/privacy", "/api/v2/server/privacy"):
        return {"data": {"version": 1, "revision": 1, "enabled": False, "keys": []}}
    if path == "/api/v2/server/machine/control":
        return {"host_monitoring": False, "command": None}
    if path == "/api/v2/server/machine/nodes":
        return {"machine_id": machine_id, "nodes": nodes, "host_monitoring": False,
                "base_config": {"pull_interval": 30, "push_interval": 10}}
    if path == "/api/v2/server/machine/report":
        acks = {}
        for item in (payload or {}).get("nodes") or []:
            nid = str(item.get("node_id"))
            acks[nid] = {
                "accepted": True,
                "epoch": item.get("epoch") or "probe",
                "sequence": item.get("sequence", 1),
            }
        return {"accepted": True, "host_metrics_version": 1, "nodes": acks}


def snapshot(node_id, sequence, config, users):
    return {"data": {"control": {"epoch": "probe", "sequence": sequence, "node_id": node_id,
                                 "config": {**config, "rate_version": RATE_VERSION}, "users": users}}}


def traffic_receipt(payload):
    if payload.get("traffic_accounting") != "scoped-v3":
        raise ValueError("unexpected traffic accounting")
    if payload.get("rate_version") != RATE_VERSION:
        raise ValueError("unexpected sampled rate version")
    return {"receipt": {"report_id": payload["report_id"], "accepted": True}}
