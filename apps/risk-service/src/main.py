from enum import Enum
from typing import Literal

from fastapi import FastAPI
from pydantic import BaseModel, Field

app = FastAPI(title="Anytime Risk Service", version="0.2.0")


class Decision(str, Enum):
    allow = "allow"
    review = "review"
    block = "block"


class RiskRequest(BaseModel):
    user_id: str = Field(min_length=1)
    amount_minor: int = Field(gt=0)
    recent_conversion_count: int = Field(ge=0)
    destination_is_new: bool
    channel: str = Field(pattern="^(pwa|mobile|whatsapp)$")
    kyc_status: Literal["approved", "pending", "review", "rejected"] = "approved"
    account_age_days: int = Field(default=365, ge=0)
    failed_attempts_15m: int = Field(default=0, ge=0)
    distinct_devices_24h: int = Field(default=1, ge=1)
    geo_distance_km: int = Field(default=0, ge=0)
    minutes_since_last_location: int = Field(default=1440, ge=1)
    anonymous_ip: bool = False
    sanctions_hit: bool = False
    pep_hit: bool = False
    device_is_emulator: bool = False
    amount_to_available_balance_bp: int = Field(default=0, ge=0)


class RiskSignal(BaseModel):
    code: str
    weight: int


class RiskResponse(BaseModel):
    score: int = Field(ge=0, le=100)
    decision: Decision
    reasons: list[str]
    model_version: str
    risk_band: Literal["low", "medium", "high"]
    required_actions: list[str]
    signals: list[RiskSignal]


class BatchRiskRequest(BaseModel):
    items: list[RiskRequest] = Field(min_length=1, max_length=100)


class BatchRiskResponse(BaseModel):
    results: list[RiskResponse]
    total: int
    average_score: int
    decision_counts: dict[str, int]
    highest_risk_user_id: str


def score_risk(request: RiskRequest) -> RiskResponse:
    score = 5
    reasons = ["baseline_customer_risk"]
    signals = [RiskSignal(code="baseline_customer_risk", weight=5)]

    def add(reason: str, weight: int) -> None:
        nonlocal score
        score += weight
        reasons.append(reason)
        signals.append(RiskSignal(code=reason, weight=weight))

    if request.amount_minor > 500_000:
        add("amount_above_5000_usd", 55)
    elif request.amount_minor > 100_000:
        add("amount_above_1000_usd", 25)
    if request.recent_conversion_count >= 5:
        add("velocity_5_or_more", 35)
    elif request.recent_conversion_count >= 3:
        add("velocity_3_or_more", 20)
    if request.destination_is_new:
        add("new_destination", 10)
    if request.channel == "whatsapp":
        add("conversational_channel", 5)
    if request.kyc_status == "rejected":
        add("kyc_rejected", 100)
    elif request.kyc_status in ("pending", "review"):
        add("kyc_not_approved", 25)
    if request.account_age_days < 7:
        add("account_younger_than_7_days", 15)
    if request.failed_attempts_15m >= 5:
        add("failed_attempts_5_or_more", 25)
    elif request.failed_attempts_15m >= 3:
        add("failed_attempts_3_or_more", 15)
    if request.distinct_devices_24h >= 3:
        add("device_velocity_3_or_more", 15)
    if request.geo_distance_km * 60 > request.minutes_since_last_location * 1000:
        add("impossible_geo_velocity", 45)
    if request.anonymous_ip:
        add("anonymous_ip", 15)
    if request.sanctions_hit:
        add("sanctions_hit", 100)
    if request.pep_hit:
        add("politically_exposed_person", 30)
    if request.device_is_emulator:
        add("emulated_device", 10)
    if request.amount_to_available_balance_bp > 9000:
        add("amount_above_90_percent_of_balance", 25)
    elif request.amount_to_available_balance_bp > 5000:
        add("amount_above_50_percent_of_balance", 10)

    score = min(score, 100)
    decision = Decision.allow if score < 30 else Decision.review if score < 70 else Decision.block
    if decision == Decision.block:
        actions = ["block_transaction", "create_compliance_case"]
    elif decision == Decision.review:
        actions = ["step_up_authentication", "manual_risk_review"]
    else:
        actions = []
    return RiskResponse(
        score=score,
        decision=decision,
        reasons=reasons,
        model_version="rules-2026.12.2",
        risk_band="low" if score < 30 else "medium" if score < 70 else "high",
        required_actions=actions,
        signals=signals,
    )


@app.get("/health")
def health() -> dict[str, str]:
    return {"status": "ok", "service": "risk", "model_version": "rules-2026.12.2"}


@app.post("/v1/risk/score", response_model=RiskResponse)
def risk_score(request: RiskRequest) -> RiskResponse:
    return score_risk(request)


@app.post("/v1/risk/analytics", response_model=BatchRiskResponse)
def risk_analytics(request: BatchRiskRequest) -> BatchRiskResponse:
    results = [score_risk(item) for item in request.items]
    counts = {decision.value: 0 for decision in Decision}
    for result in results:
        counts[result.decision.value] += 1
    highest_index = max(range(len(results)), key=lambda index: (results[index].score, -index))
    return BatchRiskResponse(
        results=results,
        total=len(results),
        average_score=sum(result.score for result in results) // len(results),
        decision_counts=counts,
        highest_risk_user_id=request.items[highest_index].user_id,
    )
