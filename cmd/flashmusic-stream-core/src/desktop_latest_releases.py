"""Anonymous, read-only latest-series lists. Independent implementation."""
import base64,hashlib,json,struct,sys,time
from pathlib import Path
from urllib.parse import parse_qsl,urlsplit,urlencode,quote
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_guest_search as guest
PATH='/reading/distribution/category/landpage/v1/'

def body_for(genre):
    if genre not in ('short_play','comic_series','ai_series'):raise ValueError('invalid-genre')
    selections={key:[] for key in ('category_dim_epoch','online_time','gender','category_dim_role','genre','creation_status','sort','category_dim_theme')}
    selections.update(genre=[genre],sort=['online_time'],online_time=[] if genre=='short_play' else ['days_7'])
    return {'req_scene':'default' if genre=='short_play' else genre,'req_type':'only_content','need_selector_panel':False,
        'offset':0,'limit':18,'session_id':'','filter_ids':'','select_items':selections}

def prepare(context,genre,now_ms=None):
    return prepare_payload(context,body_for(genre),now_ms)

def prepare_payload(context,payload,now_ms=None):
    from phone_account_signing import passport_components
    from phone_account_medusa import medusa,VERSION
    from phone_account_medusa_digest import selector
    body=json.dumps(payload,ensure_ascii=False,separators=(',',':')).encode()
    if len(body)>128*1024:raise ValueError('payload-too-large')
    now=int(time.time()*1000) if now_ms is None else now_ms
    baseline,headers=guest.prepare(context,'latest',0,'short',now)
    common=dict(parse_qsl(urlsplit(baseline).query,keep_blank_values=True))
    for delta in range(256):
        ticket=now+delta;seconds=ticket//1000
        encoded=urlencode([(key,common[key]) for key in guest.FIELDS]+[('ts',str(seconds)),('_rticket',str(ticket))],quote_via=quote,safe="-_.!~*'()").encode()
        if (selector(hashlib.new('sm3',encoded).digest(),hashlib.md5(body).digest(),seconds)&15)%3==2:break
    else:raise ValueError('signature-unavailable')
    headers.update(passport_components(encoded,body,seconds))
    raw=base64.b64decode(medusa(encoded,body,seconds,common['device_id']),validate=True);mask=struct.pack('<I',seconds)*5
    if bytes(a^b for a,b in zip(raw[:20],mask))!=VERSION:raise ValueError('unknown-frame')
    frame=bytes.fromhex('03000000f7e85ffad7d7dc3bd62ac87057cf6118')
    headers['X-Medusa']=base64.b64encode(bytes(a^b for a,b in zip(frame,mask))+raw[20:]).decode()
    headers.update({'Content-Type':'application/json; charset=UTF-8','X-SS-REQ-TICKET':str(ticket),
        'X-Reading-Request':str(ticket)+'-'+headers['X-Reading-Request'].split('-',1)[1]})
    return 'https://'+guest.HOST+PATH+'?'+encoded.decode(),body,headers

def parse(value,genre):
    body_for(genre)
    if not isinstance(value,dict) or str(value.get('code'))!='0':raise ValueError('latest-rejected')
    data=value.get('data');rows=data.get('video_data') if isinstance(data,dict) else None
    if not isinstance(rows,list) or len(rows)>100:raise ValueError('invalid-latest')
    items={}
    for row in rows:
        if not isinstance(row,dict):continue
        identity=str(row.get('series_id',''));title=row.get('title');count=row.get('episode_cnt')
        if not identity.isascii() or not identity.isdecimal() or not 8<=len(identity)<=24 or not isinstance(title,str) or not title.strip() or len(title)>300:continue
        if type(count) is not int or not 1<=count<=100000 or row.get('disable_play') is True:continue
        def text(value,limit):return value[:limit] if isinstance(value,str) else ''
        items[identity]={'seriesId':identity,'title':title.strip(),'cover':text(row.get('cover'),8192),'intro':text(row.get('video_desc'),2000),
            'actors':[],'tags':[{'short_play':'真人','comic_series':'漫剧','ai_series':'AI剧'}[genre]],'episodeCount':count,'webAccessibleEpisodes':0,
            'source':'novelfm','hotText':'最新上架' if genre=='short_play' else '7天内上新'}
    if not items:raise ValueError('latest-unavailable')
    return list(items.values())[:20]

def latest(context,genre,client_factory=None):
    url,body,headers=prepare(context,genre)
    return parse(read_payload(url,body,headers,client_factory),genre)

def read_payload(url,body,headers,client_factory=None):
    import requests
    target=urlsplit(url)
    if target.scheme!='https' or target.netloc!=guest.HOST or target.path not in (PATH,'/novel/player/video_detail/v1/') or target.fragment:raise ValueError('invalid-list-route')
    with (client_factory or requests.Session)() as client:
        client.trust_env=False;client.auth=None;client.headers.clear();client.cookies.clear()
        request=client.prepare_request(requests.Request('POST',url,headers=headers,data=body))
        if request.url!=url or request.body!=body or client.cookies:raise ValueError('request-changed')
        if client.get_adapter(url).max_retries.total!=0:raise ValueError('retry-prohibited')
        started=time.monotonic()
        with client.send(request,timeout=(5,12),allow_redirects=False,stream=True,verify=True) as response:
            if response.status_code!=200:raise ValueError('latest-http-error')
            raw=bytearray()
            for chunk in response.iter_content(65536):
                raw.extend(chunk)
                if len(raw)>guest.LIMIT or time.monotonic()-started>17:raise ValueError('latest-response-limit')
            return json.loads(raw)

if __name__=='__main__':
    try:guest.worker(lambda context,args:latest(context,args['genre']))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"latest-unavailable"}')
