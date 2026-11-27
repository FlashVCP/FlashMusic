"""Public actor catalogue. Protocol facts only; independent implementation.

Reference endpoints/field names: zfdang/hongguo-open-player @ de2e0f9.
Actor IDs are NOT user IDs. No login, follow action or account profile reads.
"""
import base64,hashlib,json,re,struct,sys,time
from pathlib import Path
from urllib.parse import parse_qsl,urlencode,urlsplit,quote
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_guest_search as guest
PROFILE='/reading/user/celebrity/homepage/v1/'
WORKS='/reading/user/celebrity/works/v1/'
def requested_count(offset):return min(1000,((offset//100)+1)*100)

def actor_id(value):
    if not isinstance(value,str) or not re.fullmatch(r'[A-Za-z0-9_-]{8,128}',value):raise ValueError('invalid-actor-id')
    return value

def prepare(context,identity,kind,offset=0,now_ms=None):
    actor_id(identity)
    if kind not in ('profile','works') or type(offset) is not int or not 0<=offset<=1000:raise ValueError('invalid-actor-page')
    from phone_account_signing import passport_components
    from phone_account_medusa import medusa,VERSION
    from phone_account_medusa_digest import selector
    now=int(time.time()*1000) if now_ms is None else now_ms
    baseline,headers=guest.prepare(context,'actor',0,'short',now)
    common=dict(parse_qsl(urlsplit(baseline).query,keep_blank_values=True))
    # Provider may ignore offset; read a bounded prefix and page locally.
    fields=[('encrypted_celebrity_id',identity)] if kind=='profile' else [('encrypted_celebrity_ids',identity),('offset','0'),('count',str(requested_count(offset))),('req_scene','0')]
    pairs=[(k,common[k]) for k in guest.FIELDS]+fields
    for delta in range(256):
        ticket=now+delta;seconds=ticket//1000
        encoded=urlencode(pairs+[('ts',str(seconds)),('_rticket',str(ticket))],quote_via=quote,safe="-_.!~*'()").encode()
        if (selector(hashlib.new('sm3',encoded).digest(),bytes(16),seconds)&15)%3==2:break
    else:raise ValueError('signature-unavailable')
    headers.update(passport_components(encoded,b'',seconds))
    raw=base64.b64decode(medusa(encoded,b'',seconds,common['device_id']),validate=True);mask=struct.pack('<I',seconds)*5
    if bytes(a^b for a,b in zip(raw[:20],mask))!=VERSION:raise ValueError('unknown-frame')
    frame=bytes.fromhex('03000000f7e85ffad7d7dc3bd62ac87057cf6118')
    headers['X-Medusa']=base64.b64encode(bytes(a^b for a,b in zip(frame,mask))+raw[20:]).decode()
    headers['X-SS-REQ-TICKET']=str(ticket);headers['X-Reading-Request']=str(ticket)+'-'+headers['X-Reading-Request'].split('-',1)[1]
    return 'https://'+guest.HOST+(PROFILE if kind=='profile' else WORKS)+'?'+encoded.decode(),headers

def text(value,limit):
    return value.strip()[:limit] if isinstance(value,str) and not re.search(r'[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]',value) else ''

def data(root):
    if not isinstance(root,dict) or str(root.get('code'))!='0' or not isinstance(root.get('data'),dict):raise ValueError('actor-unavailable')
    return root['data']

def parse_profile(root,identity):
    actor_id(identity);value=data(root).get('celebrity_info')
    if not isinstance(value,dict):raise ValueError('actor-unavailable')
    supplied=value.get('celebrity_id')
    if supplied is not None and str(supplied)!=identity:raise ValueError('actor-mismatch')
    name=text(value.get('nickname'),80)
    if not name:raise ValueError('actor-name-missing')
    return {'actorId':identity,'name':name,'intro':text(value.get('intro'),4000)}

def parse_works(root,identity,offset=0):
    actor_id(identity)
    if type(offset) is not int or not 0<=offset<=1000:raise ValueError('invalid-actor-page')
    groups=data(root).get('works');value=groups.get(identity) if isinstance(groups,dict) else None
    if not isinstance(value,dict) or not isinstance(value.get('video_list'),list) or len(value['video_list'])>1000:raise ValueError('actor-works-unavailable')
    result={}
    for row in value['video_list']:
        if not isinstance(row,dict):continue
        sid=str(row.get('series_id',''));title=text(row.get('title'),300);count=row.get('episode_cnt',0)
        if not re.fullmatch(r'[0-9]{8,24}',sid) or not title or type(count) is not int or not 0<=count<=100000:continue
        result[sid]={'seriesId':sid,'title':title,'intro':text(row.get('video_desc'),2000),'cover':text(row.get('cover'),8192),'actors':[],'tags':[],
            'episodeCount':count,'webAccessibleEpisodes':0,'source':'novelfm'}
    total=value.get('total_count');total=total if type(total) is int and 0<=total<=100000 else None
    items=list(result.values())[:requested_count(offset)]
    if value['video_list'] and not items:raise ValueError('unrecognized-actor-works')
    return {'actorId':identity,'items':items,'requestedCount':requested_count(offset),'total':total}

def read(context,identity,kind,offset=0,client_factory=None):
    import requests
    url,headers=prepare(context,identity,kind,offset)
    with (client_factory or requests.Session)() as client:
        client.trust_env=False;client.auth=None;client.headers.clear();client.cookies.clear()
        request=client.prepare_request(requests.Request('GET',url,headers=headers))
        if request.url!=url or request.body is not None or client.cookies or client.get_adapter(url).max_retries.total!=0:raise ValueError('request-changed')
        started=time.monotonic()
        with client.send(request,timeout=(5,12),stream=True,allow_redirects=False,verify=True) as response:
            if response.status_code!=200:raise ValueError('actor-http-error')
            raw=bytearray()
            for chunk in response.iter_content(65536):
                raw.extend(chunk)
                if len(raw)>guest.LIMIT or time.monotonic()-started>17:raise ValueError('actor-response-limit')
            root=json.loads(raw)
    return parse_profile(root,identity) if kind=='profile' else parse_works(root,identity,offset)

if __name__=='__main__':
    try:guest.worker(lambda ctx,args:read(ctx,args['actorId'],args['kind'],args.get('offset',0)))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"actor-unavailable"}')
