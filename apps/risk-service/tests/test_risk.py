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
