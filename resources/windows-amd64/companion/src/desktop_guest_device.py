"""One durable anonymous initialization before first catalog read.

No account restoration, SMS or catalog request. The existing initializer owns
the exclusive attempt marker and rejects replays after ambiguous outcomes.
"""
import json,sys,time,traceback
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))

INITIALIZATION_WAIT_SECONDS = 40


def wait_for_initialization(path, load):
    """Join the live OS-lock owner; never issue a second registration.

    A marker alone does not prove a worker is still alive. Once the lock is
    released, accept only a validated durable result and otherwise stop.
    """
    from phone_account_device import registration_lock, InitializationError
    deadline = time.monotonic() + INITIALIZATION_WAIT_SECONDS
    while time.monotonic() < deadline:
        try:
            with registration_lock(path):
                context = load(path)
                if context is not None:
                    return context
                break
        except InitializationError as error:
            if str(error) != 'registration-in-progress':
                raise
        time.sleep(min(0.05, max(0, deadline - time.monotonic())))
    raise InitializationError('registration-in-progress')


def ensure(device,*,initializer=None,loader=None):
    from desktop_spare_player import device_path,anonymous_client
    from phone_account_device import initialize,load_context,COOKIE_NAMES,InitializationError
    supplied=Path(device)
    if not supplied.is_absolute() or supplied.name!='playback-spare.dpapi':raise ValueError('invalid-guest-device')
    path=device_path(supplied.parent)
    load=loader or load_context
    def anonymous(context):
        cookies=context.get('cookies',{})
        if not isinstance(cookies,dict) or set(cookies)-COOKIE_NAMES or cookies.get('store-region-src')=='uid':raise ValueError('not-anonymous')
    context=load(path)
    if context is not None:
        anonymous(context)
        return {'ready':True,'reused':True}
    try:
        (initializer or initialize)(path,client_factory=anonymous_client)
    except InitializationError as error:
        if str(error) != 'registration-in-progress':
            raise
        context = wait_for_initialization(path, load)
        anonymous(context)
        return {'ready':True,'reused':True}
    context=load(path)
    if context is None:raise ValueError('guest-device-unavailable')
    anonymous(context)
    return {'ready':True,'reused':False}

_diagnostic_path = None

def main():
    global _diagnostic_path
    if len(sys.argv)!=3 or sys.argv[1]!='--protocol-root':raise ValueError('invalid-runtime')
    sys.path.insert(0,str(Path(sys.argv[2]).resolve(strict=True)))
    raw=sys.stdin.buffer.read(16385)
    if len(raw)>16384:raise ValueError('input-limit')
    args=json.loads(raw)
    if not isinstance(args,dict) or set(args)!={'devicePath'} or not isinstance(args['devicePath'],str):raise ValueError('invalid-input')
    allowed=Path(args['devicePath'])
    _diagnostic_path=allowed.parent/'guest-initialization-diagnostic.json'
    def guard(event,values):
        if event=='open' and isinstance(values[0],str) and values[0].lower().endswith('.dpapi'):
            if Path(values[0]).absolute()!=allowed:raise ValueError('account-file-prohibited')
    sys.addaudithook(guard)
    return ensure(allowed)

if __name__=='__main__':
    try:sys.stdout.buffer.write(json.dumps({'ok':True,'value':main()}).encode())
    except Exception as error:
        try:
            if _diagnostic_path is not None:
                _diagnostic_path.write_text(json.dumps({'errorType':type(error).__name__,'frames':[{'file':Path(f.filename).name,'function':f.name,'line':f.lineno} for f in traceback.extract_tb(error.__traceback__)[-8:]]}),encoding='utf8')
        except Exception:pass
        sys.stdout.buffer.write(b'{"ok":false,"error":"guest-device-unavailable"}')
