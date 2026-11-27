"""Authenticated loopback UI adapter for explicit, local-only preparation recovery."""
import re

STATES=frozenset(('ready','not-started','continuation-ready','saved-response-ready',
                 'transport-unconfirmed','service-rejected','tls-rejected','local-storage',
                 'review-required','busy','recovery-incomplete','prepared','unsupported'))

def public_status(value):
    if not isinstance(value,dict) or value.get('state') not in STATES:
        return {'state':'review-required'}
    result={'state':value['state']}
    for key in ('canContinue','canPrepareNewAttempt','canResumeRecovery','alreadyPrepared'):
        if type(value.get(key)) is bool:result[key]=value[key]
    ticket=value.get('recoveryTicket')
    if isinstance(ticket,str) and re.fullmatch('[0-9a-f]{64}',ticket):result['recoveryTicket']=ticket
    return result

def install(server,data):
    from fastapi import APIRouter,HTTPException,Request
    from starlette.concurrency import run_in_threadpool
    from desktop_hls_service import DESKTOP_ORIGINS
    router=APIRouter(prefix='/desktop/playback-preparation')
    @router.post('')
    async def command(request:Request):
        if not server._keys.is_valid(request.headers.get('x-api-key','')):raise HTTPException(401)
        if request.headers.get('origin') not in (None,*DESKTOP_ORIGINS):raise HTTPException(403)
        try:
            import json
            raw=await request.body()
            if len(raw)>2048:raise ValueError()
            payload=json.loads(raw)
            if not isinstance(payload,dict):raise ValueError()
            if payload.get('action')=='review':
                callback=getattr(server.H,'_desktop_sdk_preparation_status',None)
                result=await run_in_threadpool(callback,data) if callable(callback) else {'state':'unsupported'}
            elif payload.get('action')=='prepare':
                token=payload.get('ticket')
                if payload.get('confirmed') is not True or not isinstance(token,str) or not re.fullmatch('[0-9a-f]{64}',token):raise ValueError()
                callback=getattr(server.H,'_desktop_sdk_prepare_recovery',None)
                if not callable(callback):raise ValueError()
                result=await run_in_threadpool(callback,data,token,confirmed=True)
            else:raise ValueError()
            return public_status(result)
        except Exception:
            raise HTTPException(409,'状态已变化或操作未完成，请重新检查播放准备状态。') from None
    server.app.include_router(router)
