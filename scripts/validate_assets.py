from pathlib import Path
import json
import yaml

ROOT = Path(__file__).resolve().parents[1]

with (ROOT / "contracts/openapi.yaml").open() as handle:
    openapi = yaml.safe_load(handle)
assert openapi["openapi"].startswith("3.1."), "OpenAPI 3.1 is required"
assert openapi["paths"], "API paths are required"
for path, methods in openapi["paths"].items():
    assert path.startswith("/"), path
    assert isinstance(methods, dict) and methods, path
for name, schema in openapi["components"]["schemas"].items():
    assert isinstance(schema, dict), name

with (ROOT / "compose.yaml").open() as handle:
    compose = yaml.safe_load(handle)
required_services = {
    "postgres", "api", "api-worker", "risk-service", "pwa", "tigerbeetle",
    "keycloak", "temporal", "kafka", "daprd", "apisix", "mojaloop-simulator",
    "prometheus", "grafana",
}
missing = required_services.difference(compose["services"])
assert not missing, f"Compose services missing: {sorted(missing)}"

with (ROOT / "deploy/keycloak/anytime-realm.json").open() as handle:
    realm = json.load(handle)
assert realm["realm"] == "anytime"
assert {client["clientId"] for client in realm["clients"]} >= {"anytime-pwa", "anytime-mobile", "anytime-api"}
assert all(client["attributes"]["pkce.code.challenge.method"] == "S256" for client in realm["clients"] if client["clientId"] in {"anytime-pwa", "anytime-mobile"})

for name in ("platform.yaml", "gateway.yaml", "security.yaml", "kustomization.yaml"):
    with (ROOT / "deploy/kubernetes" / name).open() as handle:
        documents = list(yaml.safe_load_all(handle))
    assert documents and all(isinstance(document, dict) for document in documents), name

proto = (ROOT / "contracts/events/anytime/events/v1/platform.proto").read_text()
assert 'syntax = "proto3";' in proto
assert "package anytime.events.v1;" in proto
for event in ("LedgerPosted", "ConversionCompleted", "MojaloopTransferChanged", "ReconciliationBreakOpened", "MerchantRefundChanged", "CardDisputeChanged"):
    assert f"message {event}" in proto

print(f"Validated {len(openapi['paths'])} API paths, {len(compose['services'])} Compose services, realm clients, Kubernetes assets, and event schemas")
