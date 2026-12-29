from fastapi.testclient import TestClient
from src.main import app

client = TestClient(app)


def test_low_value_new_destination_is_allowed():
    response = client.post("/v1/risk/score", json={
        "user_id": "user-1", "amount_minor": 10_000,
        "recent_conversion_count": 0, "destination_is_new": True, "channel": "pwa"
    })
    assert response.status_code == 200
    assert response.json()["score"] == 15
    assert response.json()["decision"] == "allow"


def test_velocity_and_amount_require_review():
    response = client.post("/v1/risk/score", json={
        "user_id": "user-1", "amount_minor": 200_000,
        "recent_conversion_count": 4, "destination_is_new": True, "channel": "mobile"
    })
    assert response.json()["decision"] == "review"
    assert "amount_above_1000_usd" in response.json()["reasons"]


def test_high_value_high_velocity_is_blocked():
    response = client.post("/v1/risk/score", json={
        "user_id": "user-1", "amount_minor": 600_000,
        "recent_conversion_count": 6, "destination_is_new": True, "channel": "pwa"
    })
    assert response.json()["decision"] == "block"
    assert response.json()["score"] == 100


def test_health():
    assert client.get("/health").json()["status"] == "ok"


def base_request(user_id="user-1"):
    return {
        "user_id": user_id, "amount_minor": 10_000,
        "recent_conversion_count": 0, "destination_is_new": False, "channel": "pwa"
    }


def test_impossible_geo_velocity_requires_step_up_and_review():
    response = client.post("/v1/risk/score", json=base_request() | {
        "geo_distance_km": 4_500, "minutes_since_last_location": 30
    })
    body = response.json()
    assert body["decision"] == "review"
    assert "impossible_geo_velocity" in body["reasons"]
    assert body["required_actions"] == ["step_up_authentication", "manual_risk_review"]


def test_sanctions_hit_always_blocks_and_emits_case_action():
    response = client.post("/v1/risk/score", json=base_request() | {"sanctions_hit": True})
    body = response.json()
    assert body["score"] == 100
    assert body["decision"] == "block"
    assert "create_compliance_case" in body["required_actions"]


def test_rejected_kyc_blocks_even_a_small_transfer():
    response = client.post("/v1/risk/score", json=base_request() | {"kyc_status": "rejected"})
    assert response.json()["decision"] == "block"
    assert response.json()["risk_band"] == "high"


def test_batch_analytics_is_deterministic_and_counts_decisions():
    request = {"items": [
        base_request("low"),
        base_request("review") | {"recent_conversion_count": 4, "amount_minor": 200_000},
        base_request("blocked") | {"sanctions_hit": True},
    ]}
    first = client.post("/v1/risk/analytics", json=request)
    second = client.post("/v1/risk/analytics", json=request)
    assert first.status_code == 200
    assert first.json() == second.json()
    body = first.json()
    assert body["total"] == 3
    assert body["decision_counts"] == {"allow": 1, "review": 1, "block": 1}
    assert body["highest_risk_user_id"] == "blocked"
    assert body["average_score"] == 51
