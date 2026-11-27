"""Independent anonymous related-series contract; no user/account transport."""
import base64,hashlib,struct,sys,time
from pathlib import Path
from urllib.parse import parse_qsl,urlsplit,urlencode,quote
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_guest_search as guest
PATH='/reading/bookapi/plan/v'

def prepare(context,identity,now_ms=None,*,purpose='related'):
    from phone_account_signing import passport_components
    from phone_account_medusa import medusa,VERSION
    from phone_account_medusa_digest import selector
    if not isinstance(identity,str) or not identity.isascii() or not identity.isdecimal() or not 8<=len(identity)<=24:raise ValueError('invalid-series-id')
    now=int(time.time()*1000) if now_ms is None else now_ms
    baseline,headers=guest.prepare(context,'related',0,'short',now)
    common=dict(parse_qsl(urlsplit(baseline).query,keep_blank_values=True))
    if purpose not in ('related','seasons'):raise ValueError('invalid-plan-purpose')
    fields={'scene':'10','from':'detail_page_more_related' if purpose=='related' else 'single_col_same_ip_series','offset':'0','limit':'0','total_chapter_num':'0','current_chapter_num':'0','post_id':'0','is_horizontal_screen':'false','bookstore_tab':'0','bookstore_tab_type':'0','book_id':identity}
    if purpose=='seasons':fields['filter_ids']=identity
    pairs=[(k,common[k]) for k in guest.FIELDS]+list(fields.items())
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
    return 'https://'+guest.HOST+PATH+'?'+encoded.decode(),headers

def read_response(url,headers,client_factory=None):
    import json,requests
    destination=urlsplit(url)
    if destination.scheme!='https' or destination.netloc!=guest.HOST or destination.path!=PATH or destination.fragment:raise ValueError('invalid-related-route')
    with (client_factory or requests.Session)() as client:
        client.trust_env=False;client.auth=None;client.headers.clear();client.cookies.clear()
        request=client.prepare_request(requests.Request('GET',url,headers=headers))
        if request.url!=url or request.body is not None or client.cookies:raise ValueError('request-changed')
        if client.get_adapter(url).max_retries.total!=0:raise ValueError('retry-prohibited')
        started=time.monotonic()
        with client.send(request,timeout=(5,12),allow_redirects=False,stream=True,verify=True) as response:
            if response.status_code!=200:raise ValueError('related-http-error')
            body=bytearray()
            for chunk in response.iter_content(65536):
                body.extend(chunk)
                if len(body)>guest.LIMIT or time.monotonic()-started>17:raise ValueError('related-response-limit')
            return json.loads(body)

def parse(root,identity):
    if not isinstance(root,dict) or str(root.get('code'))!='0':raise ValueError('related-rejected')
    cells=root.get('data')
    if not isinstance(cells,list) or len(cells)>40:raise ValueError('invalid-related-data')
    found={};visited=0
    def visit(rows,depth=0):
        nonlocal visited
        if not isinstance(rows,list) or len(rows)>100 or depth>3:raise ValueError('invalid-related-cells')
        for cell in rows:
            visited+=1
            if visited>200:raise ValueError('related-too-large')
            if not isinstance(cell,dict):continue
            videos=cell.get('video_data',[])
            if not isinstance(videos,list) or len(videos)>100:raise ValueError('invalid-related-videos')
            for video in videos:
                if not isinstance(video,dict) or video.get('disable_play') is True:continue
                sid=str(video.get('series_id',''));title=video.get('title');count=video.get('episode_cnt')
                if not sid.isascii() or not sid.isdecimal() or not 8<=len(sid)<=24 or sid==identity:continue
                if not isinstance(title,str) or not title.strip() or len(title)>300 or type(count) is not int or not 1<=count<=100000:continue
                cover=video.get('cover','');intro=video.get('video_desc','')
                found.setdefault(sid,{'seriesId':sid,'title':title.strip(),'episodeCount':count,'intro':intro[:4000] if isinstance(intro,str) else '',
                    'cover':cover if isinstance(cover,str) and len(cover)<=8192 and cover.startswith('https://') else '',
                    'actors':[],'tags':[],'webAccessibleEpisodes':0,'source':'novelfm'})
            if 'cell_data' in cell:visit(cell['cell_data'],depth+1)
    visit(cells)
    return {'seriesId':identity,'items':list(found.values())[:12],'hasMore':root.get('has_more') is True or len(found)>12}

def related(context,identity):
    url,headers=prepare(context,identity)
    return parse(read_response(url,headers),identity)

if __name__=='__main__':
    try:guest.worker(lambda context,args:related(context,args['seriesId']))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"related-unavailable"}')
