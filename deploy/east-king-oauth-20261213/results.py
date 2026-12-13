import json,collections,sys
from pathlib import Path
s=collections.Counter()
fails=[];out=collections.defaultdict(list)
for l in Path(sys.argv[1] if len(sys.argv)>1 else '../suite.jsonl').read_text(encoding='utf-8-sig').splitlines():
 if not l.startswith('{'):continue
 j=json.loads(l);t=j.get("Test");act=j["Action"]
 if t and act in ['pass','fail','skip'] and '/' not in t:s[act]+=1
 if t and act=='fail':fails.append(t)
 if t and act=='output':out[t].append(j['Output'])
 if not t and act in ['pass','fail']:print(j['Package'].split('internal/')[-1],act)
print(s)
for t in fails[:40]:
 print(t,(''.join(z.strip()[:115] for z in out[t] if any(k in z.lower() for k in ['error:','expected:','actual  :','panic:','undefined:'])))[:190])
