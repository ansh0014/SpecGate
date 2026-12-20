from fastapi import APIRouter, HTTPException

from app.handlers.compile import compile_contract
from app.types.contract import CompileRequest, ContextContract

router = APIRouter()


@router.post("/compile", response_model=ContextContract, response_model_by_alias=True)
def compile_endpoint(request: CompileRequest) -> ContextContract:
    try:
        return compile_contract(request)
    except ValueError as exc:
        raise HTTPException(status_code=422, detail=str(exc)) from exc
