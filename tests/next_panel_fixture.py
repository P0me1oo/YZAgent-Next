"""Next Agent responses shared by isolated process probes."""

import subprocess


ECHO_ADDRESS = "198.51.100.10"


def setup_loopback():
    subprocess.run(["ip", "link", "set", "lo", "up"], check=True, capture_output=True)
    subprocess.run(["ip", "address", "replace", f"{ECHO_ADDRESS}/32", "dev", "lo"],
                   check=True, capture_output=True)


def control_response(path, payload, nodes):
    if path == "/api/v2/server/handshake":
        if payload.get("traffic_accounting") != "scoped-v2":
            raise ValueError("unexpected traffic accounting")
        return {"traffic_accounting": "scoped-v2", "websocket": {"enabled": False},
                "realtime": {"version": 1, "traffic_ack": True}, "host_monitoring": False,
                "log_policy": {"version": 1, "disabled": False},
                "settings": {"push_interval": 5, "pull_interval": 1}}
    if path == "/api/v2/server/machine/privacy":
        return {"data": {"version": 1, "enabled": False}}
    if path == "/api/v2/server/machine/control":
        return {"host_monitoring": False, "command": None}
    if path == "/api/v2/server/machine/nodes":
        return {"nodes": nodes, "host_monitoring": False,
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
                                 "config": config, "users": users}}}


def traffic_receipt(payload):
    if payload.get("traffic_accounting") != "scoped-v2":
        raise ValueError("unexpected traffic accounting")
    return {"receipt": {"report_id": payload["report_id"], "accepted": True}}
