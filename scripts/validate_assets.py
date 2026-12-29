from pathlib import Path
import json
import yaml

ROOT = Path(__file__).resolve().parents[1]


def load_yaml(path: Path):
    with path.open() as handle:
        return yaml.safe_load(handle)


def walk(value):
    if isinstance(value, dict):
        yield value
        for nested in value.values():
            yield from walk(nested)
    elif isinstance(value, list):
        for nested in value:
            yield from walk(nested)


openapi = load_yaml(ROOT / "contracts/openapi.yaml")
assert openapi["openapi"].startswith("3.1."), "OpenAPI 3.1 is required"
required_paths = {
    "/v1/exchange/direct/{market}/snapshot",
    "/v1/portfolio-margin",
    "/v1/options/positions",
    "/v1/exchange/rfqs",
    "/v1/exchange/rfqs/{id}/accept",
    "/v1/wallet-broadcasts/reconcile",
    "/v1/wallet-broadcasts/{id}/events",
}
missing_paths = required_paths.difference(openapi["paths"])
assert not missing_paths, f"Institutional OpenAPI paths missing: {sorted(missing_paths)}"
for path, methods in openapi["paths"].items():
    assert path.startswith("/"), path
    assert isinstance(methods, dict) and methods, path
schemas = openapi["components"]["schemas"]
required_schemas = {
    "MarketStreamSnapshot", "ExchangeOrderInput", "DerivativeInput",
    "PortfolioMarginSnapshot", "OptionInput", "OptionPosition",
    "RFQInput", "InstitutionalRFQ", "WalletBroadcast",
    "WalletBroadcastEvent", "WalletReconciliationSummary",
}
missing_schemas = required_schemas.difference(schemas)
assert not missing_schemas, f"Institutional OpenAPI schemas missing: {sorted(missing_schemas)}"
for name, schema in schemas.items():
    assert isinstance(schema, dict), name
for document in walk(openapi):
    reference = document.get("$ref")
    if not reference:
        continue
    assert reference.startswith("#/"), f"External references must be reviewed explicitly: {reference}"
    target = openapi
    for part in reference[2:].split("/"):
        part = part.replace("~1", "/").replace("~0", "~")
        assert isinstance(target, dict) and part in target, f"Unresolved OpenAPI reference: {reference}"
        target = target[part]

compose = load_yaml(ROOT / "compose.yaml")
required_services = {
    "postgres", "api", "api-worker", "risk-service", "pwa", "tigerbeetle",
    "keycloak", "temporal", "kafka", "daprd", "apisix", "mojaloop-simulator",
    "prometheus", "grafana",
}
missing = required_services.difference(compose["services"])
assert not missing, f"Compose services missing: {sorted(missing)}"

extensions = load_yaml(ROOT / "deploy/extensions/compose.yaml")
assert extensions["name"] == "anytime-extensions"
required_extensions = {
    "fluvio-sc", "fluvio-sc-setup", "fluvio-spu", "valkey", "opensearch",
    "opencti", "opencti-worker", "wazuh-indexer", "wazuh-manager",
    "wazuh-dashboard", "appsec-npm", "appsec-agent",
}
missing = required_extensions.difference(extensions["services"])
assert not missing, f"Extension services missing: {sorted(missing)}"
for name, service in extensions["services"].items():
    image = service.get("image", "")
    assert image and ":latest" not in image, f"Extension image must be pinned: {name}"
for name in ("wazuh-indexer", "wazuh-manager", "wazuh-dashboard"):
    assert extensions["services"][name]["image"].endswith(":5.0.0"), name
assert "wazuh-certs-generator" not in (ROOT / "deploy/extensions/compose.yaml").read_text()
assert not (ROOT / "deploy/extensions/generate-certs.yaml").exists(), "Obsolete Wazuh generator returned"
assert set(extensions["secrets"]) == {
    "wazuh_indexer_credentials", "wazuh_manager_credentials", "wazuh_dashboard_credentials",
}
for service in extensions["services"].values():
    for port in service.get("ports", []):
        assert str(port).startswith("127.0.0.1:"), f"Extension port is not local-only: {port}"

kubecost = load_yaml(ROOT / "deploy/extensions/kubecost-values.yaml")
assert kubecost["global"]["clusterId"] == "anytime-production"
assert kubecost["frontend"]["service"]["type"] == "ClusterIP"
assert kubecost["networkCosts"]["enabled"] is True
assert kubecost["clusterController"]["enabled"] is False
assert "kubecostFrontend" not in kubecost
assert "chart v3.3.2" in (ROOT / "deploy/extensions/kubecost-values.yaml").read_text()

appsec = load_yaml(ROOT / "deploy/extensions/appsec-localconfig/local_policy.yaml")
assert appsec["policies"]["default"]["mode"] == "detect-learn"
logging = appsec["log-triggers"][0]["appsec-logging"]["extended-logging"]
assert logging["http-headers"] is False and logging["request-body"] is False

prepare_wazuh = (ROOT / "deploy/extensions/prepare-wazuh.sh").read_text()
for required in ("VERSION=\"5.0.0\"", "certificates-conf.sh", "credentials-conf.sh", "wazuh-certs-tool-${VERSION}.sh"):
    assert required in prepare_wazuh, f"Wazuh preparation is missing {required}"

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
for event in ("LedgerPosted", "ConversionCompleted", "MojaloopTransferChanged", "ReconciliationBreakOpened", "MerchantRefundChanged", "CardDisputeChanged", "WalletBroadcastChanged"):
    assert f"message {event}" in proto
for field in ("required_confirmations", "network_fee_atomic", "nonce", "resource_budget", "replacement_hash", "provider_observed_at"):
    assert field in proto, f"Wallet lifecycle event field missing: {field}"

analytics = ROOT / "apps/analytics-service"
analytics_expectations = {
    "src/pipeline.py": ("DeltaTable", "SessionContext", "publish_fluvio", "PGPASSWORD"),
    "src/spark_job.py": ("SparkSession", "sum(", "countDistinct"),
    "src/flink_job.py": ("TableEnvironment", "execute_sql"),
    "src/ray_job.py": ("@ray.remote", "distributed_normalize"),
    "src/sedona_job.py": ("SedonaContext.create", "ST_Contains"),
}
for relative, markers in analytics_expectations.items():
    content = (analytics / relative).read_text()
    for marker in markers:
        assert marker in content, f"{relative} is missing {marker}"
for requirement in ("requirements.txt", "requirements-processing.txt", "requirements-flink.txt", "Dockerfile", "Dockerfile.flink", "tests/test_pipeline.py"):
    assert (analytics / requirement).is_file(), f"Analytics asset missing: {requirement}"

print(
    f"Validated {len(openapi['paths'])} API paths, {len(schemas)} schemas, "
    f"{len(compose['services'])} core and {len(extensions['services'])} extension services, "
    "Kubernetes assets, wallet events, analytics engines, Wazuh 5, Kubecost 3, and open-appsec policy"
)
