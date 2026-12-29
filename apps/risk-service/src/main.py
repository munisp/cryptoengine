from enum import Enum
from fastapi import FastAPI
from pydantic import BaseModel, Field

app = FastAPI(title="Anytime Risk Service", version="0.1.0")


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


class RiskResponse(BaseModel):
    score: int = Field(ge=0, le=100)
    decision: Decision
    reasons: list[str]
    model_version: str


def score_risk(request: RiskRequest) -> RiskResponse:
    score = 5
    reasons = ["baseline_customer_risk"]
    if request.amount_minor > 500_000:
        score += 55
        reasons.append("amount_above_5000_usd")
    elif request.amount_minor > 100_000:
        score += 25
        reasons.append("amount_above_1000_usd")
    if request.recent_conversion_count >= 5:
        score += 35
        reasons.append("velocity_5_or_more")
    elif request.recent_conversion_count >= 3:
        score += 20
        reasons.append("velocity_3_or_more")
    if request.destination_is_new:
        score += 10
        reasons.append("new_destination")
    if request.channel == "whatsapp":
        score += 5
        reasons.append("conversational_channel")
    score = min(score, 100)
    decision = Decision.allow if score < 30 else Decision.review if score < 70 else Decision.block
    return RiskResponse(score=score, decision=decision, reasons=reasons, model_version="rules-2026.12.1")


@app.get("/health")
def health() -> dict[str, str]:
    return {"status": "ok", "service": "risk"}


@app.post("/v1/risk/score", response_model=RiskResponse)
def risk_score(request: RiskRequest) -> RiskResponse:
    return score_risk(request)
