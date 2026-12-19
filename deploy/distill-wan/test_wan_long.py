import sqlite3, wan, tempfile, json
from pathlib import Path
# 32 complete UTC days: repeatedly reopen the database, simulate cross-midnight samples with jitter.
with tempfile.TemporaryDirectory() as d:
 root=Path(d)
 path=root/'ledger.db';wan.ROOT=root;(root/'public').mkdir()
 db=sqlite3.connect(path);wan.init(db)
 db.execute('PRAGMA synchronous=OFF');db.execute('PRAGMA journal_mode=MEMORY')
 t=0;x=0;y=0
 wan.update(db,(t,x,y,'key'))
 for day in range(32):
  for step in range(1,8640+1):
   nxt=day*86400+step*10 + (step%5 if step!=8640 or day!=31 else 0)
   x+= (nxt-t)*62785914+step%37
   y+= (nxt-t)*97583134+step%73
   t=nxt
   wan.update(db,(t,x,y,'key'))
  wan.export(db,day)
  db.close()
  db=sqlite3.connect(path);wan.init(db)
  db.execute('PRAGMA synchronous=OFF');db.execute('PRAGMA journal_mode=MEMORY')
  wan.update(db,(t,x,y,'key'))
 rows=[r for f in sorted((root/'public').glob('*.json')) for r in json.loads(f.read_text())]
 assert len(rows)==32*288
 assert all(r['start']==i*300 and r['covered_seconds']==300 for i,r in enumerate(rows))
 assert sum(r['rx_bytes'] for r in rows)==x
 assert sum(r['tx_bytes'] for r in rows)==y
 db.close()
 print('WAN_32_DAY_SYNTHETIC_PASS',len(rows),x,y)
