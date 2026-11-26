"""Personal exception endpoints — the editable table behind generation.

The panel reads and writes this table directly (it is never part of the policy
draft).  Reads return the whole set plus the current conflicts; writes that
would introduce an ``error``-severity conflict are rejected with 422 and the
diagnostics, so nothing is silently overwritten.
"""

from __future__ import annotations

from typing import Annotated

from fastapi import APIRouter, Path, Query, Request, Response

from ..app import data_envelope
from ..schemas import (
    CreatePersonalRule,
    PatchPersonalRule,
    PersonalRule,
    PersonalRuleList,
    PersonalRuleOrder,
    PersonalRuleOrderResult,
    SafeId,
)

router = APIRouter()

RuleId = Annotated[SafeId, Path()]


def _service(request: Request):
    return request.app.state.personal_rules


@router.get("/personal-rules", operation_id="listPersonalRules")
async def list_personal_rules(request: Request) -> dict:
    return data_envelope(request, PersonalRuleList(**_service(request).list_rules()))


@router.post("/personal-rules", operation_id="createPersonalRule", status_code=201)
async def create_personal_rule(request: Request, body: CreatePersonalRule) -> dict:
    return data_envelope(
        request, PersonalRule(**_service(request).create_rule(body))
    )


@router.put("/personal-rules/order", operation_id="reorderPersonalRules")
async def reorder_personal_rules(request: Request, body: PersonalRuleOrder) -> dict:
    return data_envelope(
        request, PersonalRuleOrderResult(**_service(request).reorder(body))
    )


@router.patch("/personal-rules/{rule_id}", operation_id="updatePersonalRule")
async def update_personal_rule(
    request: Request, rule_id: RuleId, body: PatchPersonalRule
) -> dict:
    return data_envelope(
        request, PersonalRule(**_service(request).update_rule(rule_id, body))
    )


@router.delete(
    "/personal-rules/{rule_id}", operation_id="deletePersonalRule", status_code=204
)
async def delete_personal_rule(
    request: Request,
    rule_id: RuleId,
    expected_revision: Annotated[int, Query(ge=1)],
) -> Response:
    _service(request).delete_rule(rule_id, expected_revision)
    return Response(status_code=204)
