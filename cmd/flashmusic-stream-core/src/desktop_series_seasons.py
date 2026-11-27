"""Independent public series-family metadata; reuses our anonymous plan transport."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
import desktop_related_series as plan

def parse(root,identity):
    if not isinstance(root,dict) or str(root.get('code'))!='0':raise ValueError('seasons-rejected')
    cells=root.get('data')
    if not isinstance(cells,list) or len(cells)>40:raise ValueError('invalid-seasons-data')
    # Only a single returned family containing the requested ID can establish order.
    families=[]
    for cell in cells:
        if not isinstance(cell,dict):raise ValueError('invalid-season-cell')
        videos=cell.get('video_data',[])
        if not isinstance(videos,list) or len(videos)>100:raise ValueError('invalid-season-videos')
        rows=[];ids=set();indices=set();invalid=False
        for v in videos:
            if not isinstance(v,dict):invalid=True;continue
            sid=v.get('series_id');index=v.get('season_index');title=v.get('title');count=v.get('episode_cnt')
            if not isinstance(sid,str) or not sid.isascii() or not sid.isdecimal() or not 8<=len(sid)<=24:invalid=True;continue
            if type(index) is not int or not 1<=index<=1000 or not isinstance(title,str) or not title.strip() or len(title)>300:invalid=True;continue
            if type(count) is not int or not 0<=count<=100000 or type(v.get('disable_play',False)) is not bool:invalid=True;continue
            if sid in ids or index in indices:invalid=True;continue
            ids.add(sid);indices.add(index);cover=v.get('cover','');intro=v.get('video_desc','')
            item={'seriesId':sid,'title':title.strip(),'episodeCount':count,'intro':intro[:4000] if isinstance(intro,str) else '',
                'cover':cover if isinstance(cover,str) and cover.startswith('https://') and len(cover)<=8192 else '',
                'tags':[],'actors':[],'source':'novelfm','webAccessibleEpisodes':0}
            rows.append({'series':item,'index':index,'available':count>0 and not v.get('disable_play',False)})
        if identity in ids:
            if invalid:raise ValueError('ambiguous-series-family')
            families.append((rows,cell.get('has_more') is True))
    if not families:
        if any(isinstance(c,dict) and c.get('video_data') for c in cells):raise ValueError('unanchored-series-family')
        return {'seriesId':identity,'currentSeason':None,'seasons':[],'hasMore':False}
    if len(families)!=1:raise ValueError('multiple-series-families')
    rows,more=families[0]
    if len(rows)>40:raise ValueError('series-family-too-large')
    current=next(x['index'] for x in rows if x['series']['seriesId']==identity)
    return {'seriesId':identity,'currentSeason':current,'seasons':sorted(rows,key=lambda x:x['index']),'hasMore':more or root.get('has_more') is True}

def seasons(context,identity):
    url,headers=plan.prepare(context,identity,purpose='seasons')
    return parse(plan.read_response(url,headers),identity)

if __name__=='__main__':
    try:plan.guest.worker(lambda context,args:seasons(context,args['seriesId']))
    except Exception:sys.stdout.buffer.write(b'{"ok":false,"error":"seasons-unavailable"}')
