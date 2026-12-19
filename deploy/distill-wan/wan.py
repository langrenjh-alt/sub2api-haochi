#!/usr/bin/python3
"""One passive inet counter pair, persisted at 5-minute UTC boundaries."""
from pathlib import Path
import sqlite3, time, datetime, json, os, subprocess, signal, math
ROOT=Path('/var/lib/distill-wan')
TABLE='distill_wan'
NFT='/usr/sbin/nft'
def nft(*a):
    return subprocess.check_output([NFT,*a],text=True,timeout=8,stderr=subprocess.PIPE)
def sample():
    def read():
        rows=json.loads(nft('-j','list','counters','inet'))['nftables']
        return {r['counter']['name']:r['counter'] for r in rows if 'counter' in r and r['counter']['table']==TABLE}
    counters=read()
    if not counters:
        nft('-f','/opt/distill-wan/wan.nft')
        counters=read()
    assert sorted(counters)==['rx','tx']
    ident=Path('/proc/sys/kernel/random/boot_id').read_text().strip()+':'+':'.join(str(counters[k]['handle']) for k in ['rx','tx'])
    return (int(time.time()),counters['rx']['bytes'],counters['tx']['bytes'],ident)
def init(db):
    db.executescript('''
    CREATE TABLE IF NOT EXISTS last (id INTEGER PRIMARY KEY, ts INTEGER, rx INTEGER, tx INTEGER, ident TEXT);
    CREATE TABLE IF NOT EXISTS buckets (start INTEGER PRIMARY KEY, rx_bytes INTEGER, tx_bytes INTEGER, covered_seconds INTEGER);
    ''')
def update(db,cur,initial=None):
    t,x,y,key=cur
    prev=db.execute('SELECT ts,rx,tx,ident FROM last WHERE id=1').fetchone()
    if not prev and initial is not None: prev=(initial,0,0,key)
    days={t//86400,(t-300)//86400}
    if prev and t<=prev[0] and key==prev[3]: return days
    with db:
        if prev and key==prev[3] and x>=prev[1] and y>=prev[2] and 0<t-prev[0]<=300:
            s,a,b,_=prev
            # Proportion only the interval straddling a boundary. Integer carry conserves bytes.
            start=s
            while start<t:
                bucket=start//300*300
                end=min(t,bucket+300)
                share=lambda value:value*(end-s)//(t-s)-value*(start-s)//(t-s)
                db.execute('''INSERT INTO buckets VALUES(?,?,?,?) ON CONFLICT(start) DO UPDATE SET
                  rx_bytes=rx_bytes+excluded.rx_bytes,tx_bytes=tx_bytes+excluded.tx_bytes,
                  covered_seconds=min(300,covered_seconds+excluded.covered_seconds)''',
                  (bucket,share(x-a),share(y-b),end-start))
                days.add(bucket//86400)
                start=end
        db.execute('INSERT OR REPLACE INTO last VALUES(1,?,?,?,?)',cur)
    return days
def export(db,day):
    p=ROOT/'public'/(datetime.datetime.fromtimestamp(day*86400,datetime.timezone.utc).date().isoformat()+'.json')
    rows=db.execute('SELECT * FROM buckets WHERE start>=? AND start<? ORDER BY start',(day*86400,(day+1)*86400))
    data=[dict(zip(('start','rx_bytes','tx_bytes','covered_seconds'),r)) for r in rows]
    if not data:return
    b=json.dumps(data,separators=(',',':')).encode()
    if p.exists() and p.read_bytes()==b:return
    tmp=p.with_suffix('.new')
    tmp.write_bytes(b);tmp.chmod(0o640);os.replace(tmp,p)
def main():
    os.umask(0o027)
    db=sqlite3.connect(ROOT/'private'/'wan.db')
    init(db)
    first=ROOT/'private'/'initial'
    initial=int(first.read_text()) if first.exists() else None
    running=True
    def stop(*args):
        nonlocal running
        running=False
    signal.signal(signal.SIGTERM,stop)
    while running:
        for day in update(db,sample(),initial):export(db,day)
        initial=None
        time.sleep(max(.1,10-time.time()%10))
    db.close()
if __name__=='__main__':main()
