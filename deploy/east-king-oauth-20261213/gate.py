from pathlib import Path
import os,sys,tempfile,socket,subprocess as sp,secrets
D=Path(__file__).resolve().parent
env=dict(os.environ,PGPASSWORD=secrets.token_hex(24),PGUSER='postgres',PGHOST='127.0.0.1',PGDATABASE='postgres',PGCONNECT_TIMEOUT='5')
with socket.socket() as a:
 a.bind(('127.0.0.1',0));env['PGPORT']=str(a.getsockname()[1])
def run(args,inp=None):
 if args[0]=='pg_ctl':
  sp.run(args,cwd=D/'backend',env=env,creationflags=getattr(sp,'CREATE_NO_WINDOW',0),stdin=sp.DEVNULL,stdout=sp.DEVNULL,stderr=sp.DEVNULL,check=True,timeout=70)
  return ''
 p=sp.run(args,cwd=D/'backend',env=env,creationflags=getattr(sp,'CREATE_NO_WINDOW',0),input=inp,stdout=sp.PIPE,stderr=sp.STDOUT)
 s=p.stdout.decode('utf-8','replace').replace(env['PGPASSWORD'],'***')
 if p.returncode:print(s[-1400:]);raise SystemExit(p.returncode)
 return s
with tempfile.TemporaryDirectory(prefix='king-isolated-') as td:
 base=Path(td);pg=base/'pg';pw=base/'init'
 pw.write_bytes((env['PGPASSWORD']+'\n').encode())
 run(['initdb','-D',str(pg),'-U','postgres','-A','scram-sha-256','--pwfile='+str(pw),'-E','UTF8','--locale=C'])
 pw.unlink()
 run(['pg_ctl','-D',str(pg),'-l',str(base/'pg.log'),'-o','-h 127.0.0.1 -p '+env['PGPORT'],'-w','start'])
 try:
  sql="""CREATE TABLE accounts(id bigint primary key,name text,platform text,type text,schedulable boolean default true,credentials jsonb,extra jsonb,status text default 'active',auto_pause_on_expired boolean default true,expires_at timestamptz,updated_at timestamptz,deleted_at timestamptz,parent_account_id bigint,concurrency integer default 1);
CREATE TABLE groups(id bigint primary key,name text,platform text,status text default 'active',deleted_at timestamptz);
CREATE TABLE account_groups(account_id bigint references accounts(id),group_id bigint references groups(id),primary key(account_id,group_id));
CREATE TABLE scheduler_outbox(event_type text,account_id bigint);
"""
  for f in ['252_group_fingerprint_monitor','253_group_rate_limit_monitor','262_group_429_schedulable_switch','263_fingerprint_manual_scheduling']:
   sql+=(D/'backend/migrations'/(f+'.sql')).read_text(encoding='utf-8-sig')+'\n'
  run(['psql','-X','-v','ON_ERROR_STOP=1','-q'],sql.encode())
  env['GROUP429_TEST_DSN']='host=127.0.0.1 port='+env['PGPORT']+' user=postgres dbname=postgres sslmode=disable'
  target=sys.argv[1];assert target in ['BASELINE','MODIFIED']
  s=run([sys.executable,str(D/'suite.py'),target])
  print(s)
  assert 'skip' not in s and 'exit=0' in s
 finally:run(['pg_ctl','-D',str(pg),'-m','fast','-w','stop'])
print('ISOLATED_POSTGRES_EXIT=0')
