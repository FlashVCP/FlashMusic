"""Public descriptive metadata only: never return video IDs, media URLs or credentials."""
import sys,re
from pathlib import Path
from urllib.parse import urlsplit,urlunsplit
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_latest_releases as requests
PATH='/novel/player/video_detail/v1/'

def series_id(value):
    if not isinstance(value,str) or not value.isascii() or not value.isdecimal() or not 8<=len(value)<=24:raise ValueError('invalid-series-id')
    return value

def parse_cast(value):
    """Public names, roles and validated actor IDs; no user IDs or schemas."""
    if not isinstance(value,list):return []
    result=[];seen=set()
    for item in value[:100]:
        if not isinstance(item,dict):continue
        name=item.get('nickname');role=item.get('role_name','')
        if not isinstance(name,str) or not name.strip() or len(name)>80 or re.search(r'[\x00-\x1f\x7f]|://',name):continue
        if not isinstance(role,str) or len(role)>100 or re.search(r'[\x00-\x1f\x7f]|://',role):role=''
        key=(name.strip(),role.strip())
        if key in seen:continue
        seen.add(key);person={'name':key[0],'role':key[1]}
        identity=str(item.get('celebrity_id',''))
        if re.fullmatch(r'[0-9]{8,24}',identity):person['actorId']=identity
        result.append(person)
        if len(result)==20:break
    return result

def prepare(context,identity,now_ms=None):
    payload={'series_id':series_id(identity),'biz_param':{'caller_scene':'single_col','detail_page_version':0,'from_video_id':'',
        'need_all_video_definition':False,'need_mp4_align':False,'source':4,'video_id_type':1}}
    url,body,headers=requests.prepare_payload(context,payload,now_ms)
    parts=urlsplit(url)
    return urlunsplit((parts.scheme,parts.netloc,PATH,parts.query,'')),body,headers

def parse(root,identity):
    series_id(identity)
    if not isinstance(root,dict) or str(root.get('code'))!='0':raise ValueError('metadata-rejected')
    data=root.get('data');video=data.get('video_data') if isinstance(data,dict) else None
    if not isinstance(video,dict) or str(video.get('series_id_str') or video.get('series_id') or '')!=identity:raise ValueError('metadata-identity-mismatch')
    title=video.get('series_title');intro=video.get('series_intro');count=video.get('episode_cnt')
    if not isinstance(title,str) or not title.strip() or len(title)>300 or type(count) is not int or not 1<=count<=100000:raise ValueError('invalid-metadata')
    notes=video.get('series_sub_title_list',[])
    notes=list(dict.fromkeys(x.strip() for x in notes if isinstance(x,str) and x.strip() and len(x)<=300))[:12] if isinstance(notes,list) else []
    return {'seriesId':identity,'title':title.strip(),'intro':intro[:8000] if isinstance(intro,str) else '',
        'episodeCount':count,'notes':notes,'cast':parse_cast(video.get('celebrities'))}

def metadata(context,identity):
    url,body,headers=prepare(context,identity)
    return parse(requests.read_payload(url,body,headers),identity)

if __name__=='__main__':
    try:requests.guest.worker(lambda context,args:metadata(context,args['seriesId']))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"metadata-unavailable"}')
