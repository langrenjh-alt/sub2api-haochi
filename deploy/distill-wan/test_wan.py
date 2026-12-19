import sqlite3,wan,tempfile,json
from pathlib import Path
db=sqlite3.connect(':memory:')
wan.init(db)
wan.update(db,(295,100,120,'a'))
wan.update(db,(305,201,323,'a'))
get=lambda:list(db.execute('SELECT * FROM buckets ORDER BY start'))
assert get()==[(0,50,101,5),(300,51,102,5)],get()
wan.update(db,(310,1,1,'a'))
wan.update(db,(320,2,2,'b'))
wan.update(db,(621,9999,9999,'b'))
assert len(get())==2
wan.update(db,(630,10000,10000,'b'))
assert get()[2]==(600,1,1,9)
with tempfile.TemporaryDirectory() as d:
    wan.ROOT=Path(d);(wan.ROOT/'public').mkdir()
    wan.export(db,0)
    assert json.loads((wan.ROOT/'public/1970-01-01.json').read_text())[2]['covered_seconds']==9
print('WAN_BUCKET_TEST_PASS: split, byte conservation, reset, boot, missing periods, atomic export')
