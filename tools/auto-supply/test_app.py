import copy
import importlib.util
import json
import io
from pathlib import Path
import tempfile
import time
import unittest
import threading
import urllib.request
import urllib.error
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('supply', Path(__file__).with_name('app.py'))
app = importlib.util.module_from_spec(spec)
spec.loader.exec_module(app)


def rule(**kw):
    return app.validate({**app.DEFAULTS, 'product_id':'product-test', 'unit_price_cents':100, **kw})


def account(aid=1, **kw):
    return dict(id=aid, name='existing', status='active', schedulable=True,
        group_ids=[53], concurrency=10, current_concurrency=8, **kw)


def quota(now=None, **kw):
    now = now or time.time()
    return dict(updated_at=now, five_hour={'utilization':20,'resets_at':now+3600},
        seven_day={'utilization':20,'resets_at':now+70000}, **kw)


class Fake:
    def __init__(self):
        self.calls = []
        self.keys = []
        self.rows = []
        self.creates = 0
        self.fail_order = False
        self.fail_create = False
        self.readback_bad = False
        self.delivery_time = time.time()-1
        self.proxies = [dict(id=11,status='active',account_count=3),dict(id=12,status='active',account_count=0)]

    def accounts(self, group=None, search=None):
        return copy.deepcopy([a for a in self.rows if not search or search in a['name']])

    def sub(self, path, method='GET', body=None):
        self.calls.append(('sub',path,method,copy.deepcopy(body)))
        if path=='/groups/all': return [dict(id=53,platform='openai',status='active')]
        if path.startswith('/proxies/'): return copy.deepcopy(self.proxies)
        if path.endswith('/usage'): return quota()
        if path=='/accounts' and method=='POST':
            self.creates += 1
            row = copy.deepcopy(body) | {'id':900,'credentials_status':{'has_access_token':True},'schedulable':True}
            self.rows.append(row)
            if self.fail_create: raise app.Fault('UPSTREAM_UNCERTAIN',502)
            return copy.deepcopy(row)
        if path=='/accounts/900':
            row = copy.deepcopy(self.rows[-1])
            if self.readback_bad: row['proxy_id']=999
            return row
        raise AssertionError(path)

    def market(self, path, method='GET', body=None, idem=None):
        self.calls.append(('market',path,method,copy.deepcopy(body)))
        if path=='/wallet': return {'purchasing_power_cents':100000}
        if path=='/orders' and method=='GET': return {'items':[]}
        if path in ('/group-supply','/plans'): return {'items':[]}
        if path.startswith('/products/'): return {'item':{'price_cents':100,'can_order':True}}
        if path=='/orders' and method=='POST':
            self.keys.append((idem,copy.deepcopy(body)))
            if self.fail_order:
                self.fail_order=False
                raise app.Fault('UPSTREAM_UNCERTAIN',502)
            return dict(total_cents=body['expected_price_cents']*body['quantity'],orders=[{'id':'order-'+str(i)} for i in range(body['quantity'])])
        if path.endswith('/json?kind=sub2'):
            return {'accounts':[{'platform':'openai','type':'oauth','credentials':{'email':'test@example.invalid','access_token':'fixture-token'}}]}
        if path.endswith('/status'): return {'can_download_json':True,'timing':{'supply':{'started_at':self.delivery_time}}}
        if path.startswith('/orders/'): return {'status':'completed','validity_minutes':120,'timing':{'supply':{'started_at':self.delivery_time}}}
        raise AssertionError(path)


class PureTests(unittest.TestCase):
    def test_all_screenshot_defaults(self):
        r=rule();self.assertEqual([r[x] for x in ['target_percent','new_capacity','five_threshold','seven_threshold','remaining_minutes','min_accounts','max_accounts','batch_limit','daily_budget_cents','cooldown_seconds','sustain_seconds','check_seconds','hours_start','hours_end']], [85,150,20,15,7,1,0,1,10000,300,60,30,0,0])

    def test_invalid_fields(self):
        for kw in ({'batch_limit':21},{'new_capacity':True},{'five_threshold':-2},{'ip_strategy':'direct'},{'unknown':1},{'max_accounts':1,'min_accounts':2},{'mode':'bad'},{'rate_multiplier':float('nan')},{'destination_groups':[2]},{'destination_groups':[53,53]},{'proxy_pool':['1']}):
            with self.subTest(kw=kw),self.assertRaises(app.Fault):rule(**kw)

    def test_fixed_needs_ip(self):
        with self.assertRaises(app.Fault):rule(ip_strategy='fixed')

    def test_concurrency_formula(self):
        now=time.time();r=rule(new_capacity=10)
        o=app.observation(r,[account()],{1:quota(now)},now)
        self.assertEqual(o['quantity'],0)
        a=account();a['current_concurrency']=16
        self.assertEqual(app.observation(r,[a],{1:quota(now)},now)['quantity'],1)

    def test_low_quota_removes_capacity(self):
        now=time.time();u=quota(now);u['five_hour']['utilization']=80
        o=app.observation(rule(),[account()],{1:u},now)
        self.assertEqual((o['capacity'],o['quantity']),(0,1))

    def test_unknown_quota_blocks(self):
        now=time.time()
        for u in ({},quota(now-661),quota(now+31),quota(now,error='upstream')):
            with self.subTest(u=u),self.assertRaises(app.Fault):app.observation(rule(),[account()],{1:u},now)

    def test_missing_reset_blocks(self):
        now=time.time();u=quota(now);u['five_hour']['resets_at']=None
        with self.assertRaises(app.Fault):app.quota_remaining(u,'five_hour',now)

    def test_expired_reset_requires_fresh_zero(self):
        now=time.time();u=quota(now);u['five_hour']={'utilization':1,'resets_at':now-1}
        with self.assertRaises(app.Fault):app.quota_remaining(u,'five_hour',now)
        u['five_hour']['utilization']=0
        self.assertEqual(app.quota_remaining(u,'five_hour',now),100)

    def test_disabled_quota_allows_unknown(self):
        o=app.observation(rule(five_threshold=-1,seven_threshold=-1),[account()],{},time.time())
        self.assertEqual(o['usable_accounts'],1)

    def test_unknown_expiry_preserves_capacity(self):
        o=app.observation(rule(),[account()],{1:quota()},time.time())
        self.assertEqual((o['usable_accounts'],o['expiry_unknown_accounts']),(1,1))

    def test_near_expiry_replaces(self):
        a=account();a['expires_at']=time.time()+400
        self.assertEqual(app.observation(rule(),[a],{1:quota()},time.time())['quantity'],1)

    def test_unknown_concurrency_blocks(self):
        a=account();a.pop('current_concurrency')
        with self.assertRaises(app.Fault):app.observation(rule(),[a],{1:quota()},time.time())

    def test_fixed_number(self):
        o=app.observation(rule(mode='fixed',min_accounts=3,batch_limit=2),[account()],{1:quota()},time.time())
        self.assertEqual(o['quantity'],2)

    def test_max_accounts_zero_unlimited(self):
        self.assertEqual(app.observation(rule(mode='interval',batch_limit=20),[],{},time.time())['quantity'],20)
        self.assertEqual(app.observation(rule(mode='interval',batch_limit=20,max_accounts=2),[account()],{1:quota()},time.time())['quantity'],1)

    def test_interval_does_not_require_quota(self):
        self.assertEqual(app.observation(rule(mode='interval'),[account()],{},time.time())['quantity'],1)

    def test_night_hours_and_cst(self):
        r=rule(hours_start=23*60,hours_end=60)
        for hour,expected in [(0,True),(23,True),(12,False),(1,False)]:
            self.assertEqual(app.in_hours(r,app.dt.datetime(2026,12,11,hour,tzinfo=app.CST).timestamp()),expected)

    def test_ip_strategies_and_reservations(self):
        p=[dict(id=1,status='active',account_count=1),dict(id=2,status='active',account_count=0)]
        self.assertEqual(app.choose_proxy(rule(),p,time.time()),2)
        self.assertEqual(app.choose_proxy(rule(),p,time.time(),{2:2}),1)
        self.assertEqual(app.choose_proxy(rule(ip_strategy='fixed',proxy_id=1),p,time.time()),1)
        self.assertEqual(app.choose_proxy(rule(proxy_pool=[1]),p,time.time()),1)
        self.assertIn(app.choose_proxy(rule(ip_strategy='random'),p,time.time()),[1,2])

    def test_ip_expired_disabled_and_missing_count(self):
        for p in ([dict(id=1,status='inactive',account_count=0)],[dict(id=1,status='active',account_count=0,expires_at=time.time()-1)],[dict(id=1,status='active')]):
            with self.subTest(p=p),self.assertRaises(app.Fault):app.choose_proxy(rule(),p,time.time())
    def test_fixed_ip_does_not_need_load_count(self):
        self.assertEqual(app.choose_proxy(rule(ip_strategy='fixed',proxy_id=1),[dict(id=1,status='active')],time.time()),1)


class EngineTests(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory();self.fake=Fake();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake)
        self.r=rule();self.id=self.engine.save(self.r,key='test-save-request-0001')
    def tearDown(self):
        self.engine.db.close();self.temp.cleanup()
    def test_paused_by_default(self):
        self.assertEqual(self.engine.rule(self.id)[0]['enabled'],0)
        self.engine.tick();self.assertEqual(self.fake.keys,[])
    def test_save_idempotent_and_mismatch(self):
        self.assertEqual(self.engine.save(self.r,key='test-save-request-0001'),self.id)
        with self.assertRaises(app.Fault):self.engine.save(rule(name='changed'),key='test-save-request-0001')
    def test_overlap_rejected(self):
        with self.assertRaises(app.Fault):self.engine.save(self.r,key='another-save-request-0002')
    def test_preview_never_buys(self):
        o=self.engine.preview(self.id);self.assertEqual(o['quantity'],1);self.assertEqual(self.fake.keys,[])
        self.assertEqual(self.fake.creates,0)
    def test_enable_requires_fresh_preview_and_confirmation(self):
        with self.assertRaises(app.Fault):self.engine.enable(self.id,True)
        self.engine.preview(self.id)
        with self.assertRaises(app.Fault):self.engine.enable(self.id,False)
        self.engine.db.execute('UPDATE rules SET preview_at=?',(time.time()-91,))
        with self.assertRaises(app.Fault):self.engine.enable(self.id,True)
    def test_timeout_reuses_key_and_body_after_restart(self):
        self.fake.fail_order=True
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        self.assertEqual(self.engine.pending(),1)
        self.engine.db.close();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake)
        self.engine.db.execute('UPDATE batches SET retry_at=0')  # Advance to the persisted retry deadline.
        self.engine.deliveries()
        self.assertEqual(len(self.fake.keys),2);self.assertEqual(self.fake.keys[0],self.fake.keys[1])
        self.assertEqual(self.engine.pending(),0);self.assertEqual(self.fake.creates,1)
    def test_import_binds_proxy_atomically_and_readback(self):
        self.engine.purchase(self.id,self.r,1);self.engine.deliveries()
        create=[c for c in self.fake.calls if c[1]=='/accounts' and c[2]=='POST'][0]
        self.assertEqual(create[3]['proxy_id'],12);self.assertEqual(create[3]['group_ids'],[53]);self.assertEqual(create[3]['concurrency'],150)
        self.assertGreater(create[3]['expires_at'],time.time()+7100)
        self.assertEqual(self.engine.state()['orders'][0]['state'],'done')
    def test_ambiguous_import_reconciles_without_recreate(self):
        self.engine.purchase(self.id,self.r,1);self.fake.fail_create=True;self.engine.deliveries()
        self.assertEqual(self.engine.state()['orders'][0]['state'],'import_unknown')
        self.engine.db.execute('UPDATE batches SET retry_at=0')
        self.engine.deliveries();self.assertEqual(self.fake.creates,1);self.assertEqual(self.engine.pending(),0)
    def test_ambiguous_import_not_found_never_retries_create(self):
        self.engine.purchase(self.id,self.r,1);self.fake.fail_create=True;self.engine.deliveries();self.fake.rows=[]
        self.engine.db.execute('UPDATE batches SET retry_at=0')
        self.engine.deliveries();self.assertEqual(self.fake.creates,1);self.assertEqual(self.engine.pending(),1)
    def test_readback_mismatch_holds_gate(self):
        self.engine.purchase(self.id,self.r,1);self.fake.readback_bad=True;self.engine.deliveries()
        self.assertEqual(self.engine.pending(),1)
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
    def test_no_second_purchase_pending(self):
        self.engine.purchase(self.id,self.r,1)
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        self.assertEqual(len(self.fake.keys),1)
    def test_budget_is_reserved_before_request(self):
        self.fake.fail_order=True
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        self.assertEqual(self.engine.spent(self.id),100)
    def test_late_purchase_confirmation_counts_current_day(self):
        self.fake.fail_order=True
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        self.engine.db.execute("UPDATE batches SET day='2026-01-01'")
        self.engine.db.execute('UPDATE batches SET retry_at=0')
        self.engine.deliveries()
        self.assertEqual(self.engine.spent(self.id),100)
    def test_budget_caps_batch(self):
        r=rule(daily_budget_cents=250,batch_limit=5);self.engine.purchase(self.id,r,5)
        self.assertEqual(self.fake.keys[0][1]['quantity'],2)
    def test_no_funds_no_request(self):
        original=self.fake.market
        self.fake.market=lambda p,*a,**kw: {'purchasing_power_cents':0} if p=='/wallet' else original(p,*a,**kw)
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        self.assertEqual(self.fake.keys,[]);self.assertEqual(self.engine.pending(),0)
    def test_pause_still_delivers(self):
        self.engine.purchase(self.id,self.r,1);self.engine.pause(self.id);self.engine.tick()
        self.assertEqual(self.engine.pending(),0);self.assertEqual(self.fake.creates,1)
    def test_enabled_edit_rejected(self):
        self.engine.preview(self.id);self.engine.enable(self.id,True)
        with self.assertRaises(app.Fault):self.engine.save(self.r,rid=self.id)
    def test_pending_edit_rejected(self):
        self.engine.purchase(self.id,self.r,1)
        with self.assertRaises(app.Fault):self.engine.save(self.r,rid=self.id)
    def test_sustained_gap_then_buy(self):
        self.engine.preview(self.id);self.engine.enable(self.id,True);self.engine.tick();self.assertEqual(self.fake.keys,[])
        self.engine.db.execute('UPDATE rules SET last_check=0,shortage_at=?',(time.time()-61,));self.engine.tick()
        self.assertEqual(len(self.fake.keys),1)
    def test_price_change_pauses(self):
        self.engine.preview(self.id);self.engine.enable(self.id,True)
        original=self.fake.market
        self.fake.market=lambda p,*a,**kw: {'item':{'price_cents':101,'can_order':True}} if p.startswith('/products/') else original(p,*a,**kw)
        self.engine.db.execute('UPDATE rules SET shortage_at=?,last_check=0',(time.time()-61,))
        self.engine.tick();self.assertEqual(self.engine.rule(self.id)[0]['enabled'],0);self.assertEqual(self.fake.keys,[])
    def test_state_does_not_disclose_secrets(self):
        self.engine.purchase(self.id,self.r,1);self.engine.deliveries()
        output=json.dumps(self.engine.state())
        self.assertNotIn('fixture-token',output);self.assertNotIn('test@example.invalid',output)


class PagingTests(unittest.TestCase):
    def test_duplicate_page_and_total_change_rejected(self):
        c=app.Client({'market_url':'https://example.invalid','market_key':'x','sub2_url':'http://localhost','admin_key':'y'})
        for pages in ([{'items':[{'id':1}],'total':2},{'items':[{'id':1}],'total':2}],[{'items':[{'id':1}],'total':2},{'items':[{'id':2}],'total':3}],[{'items':[],'total':2}]):
            with patch.object(c,'sub',side_effect=pages),self.assertRaises(app.Fault):c.accounts(53)


class ImportSettingsTests(unittest.TestCase):
    setUp = EngineTests.setUp
    tearDown = EngineTests.tearDown
    def test_custom_settings_written_and_verified(self):
        r=rule(priority=7,rate_multiplier=0.045,account_settings=dict(ws_mode='http_bridge',fingerprint_mode='session',
            passthrough='disabled',flatten_namespaces='enabled',codex_cli_only='enabled',allow_app_server='enabled',
            compact_mode='force_on',long_context_billing='disabled',load_factor=80,auto_pause_on_expired=False,
            validity_minutes=30,model_mapping={'client':'upstream'},compact_model_mapping={'client':'compact'}))
        self.engine.purchase(self.id,r,1);self.engine.deliveries()
        self.assertEqual(self.engine.pending(),0)
        a=self.fake.rows[0]
        self.assertEqual((a['priority'],a['rate_multiplier'],a['load_factor']),(7,0.045,80))
        self.assertEqual(a['extra']['openai_oauth_responses_websockets_v2_mode'],'http_bridge')
        self.assertTrue(a['extra']['openai_oauth_responses_websockets_v2_enabled'])
        self.assertEqual(a['extra']['codex_fingerprint_mode'],'session')
        self.assertFalse(a['extra']['openai_passthrough']);self.assertFalse(a['extra']['openai_long_context_billing_enabled'])
        self.assertTrue(a['extra']['codex_cli_only']);self.assertTrue(a['extra']['codex_cli_only_allow_app_server'])
        self.assertEqual(a['credentials']['model_mapping'],{'client':'upstream'})
        self.assertEqual(a['credentials']['compact_model_mapping'],{'client':'compact'})
        self.assertLess(a['expires_at'],time.time()+1801);self.assertFalse(a['auto_pause_on_expired'])
    def test_explicit_off_clears_legacy_and_overrides_file(self):
        base={'openai_ws_enabled':True,'responses_websockets_v2_enabled':True,'openai_oauth_passthrough':True,'codex_fingerprint_mode':'full','email':'keep@example.invalid'}
        extra,written=app.import_extra(base,app.validate_import({'ws_mode':'off','fingerprint_mode':'off','passthrough':'disabled'}))
        self.assertEqual(extra['codex_fingerprint_mode'],'off');self.assertFalse(extra['openai_oauth_responses_websockets_v2_enabled'])
        self.assertFalse(extra['openai_passthrough']);self.assertNotIn('openai_ws_enabled',extra);self.assertNotIn('openai_oauth_passthrough',extra)
        self.assertEqual(extra['email'],'keep@example.invalid');self.assertTrue(base['openai_ws_enabled'])
    def test_inherit_keeps_file_settings(self):
        base={'codex_fingerprint_mode':'device','openai_oauth_responses_websockets_v2_mode':'ctx_pool'}
        extra,written=app.import_extra(base,app.IMPORT_DEFAULTS)
        self.assertEqual(extra,base);self.assertEqual(written,{})
    def test_ws_and_fingerprint_all_native_values(self):
        for ws in ('off','ctx_pool','passthrough','http_bridge'):
            for fp in ('off','device','session','full'):
                extra,_=app.import_extra({},app.validate_import({'ws_mode':ws,'fingerprint_mode':fp}))
                self.assertEqual(extra['openai_oauth_responses_websockets_v2_mode'],ws);self.assertEqual(extra['codex_fingerprint_mode'],fp)
    def test_invalid_import_settings_rejected(self):
        for settings in ({'ws_mode':'shared'},{'fingerprint_mode':'unknown'},{'passthrough':True},{'load_factor':0},{'auto_pause_on_expired':'true'},{'validity_minutes':-1},{'model_mapping':[]},{'model_mapping':{'x':1}},{'unknown':True},{'allow_app_server':'enabled','codex_cli_only':'disabled'}):
            with self.subTest(settings=settings),self.assertRaises(app.Fault):rule(account_settings=settings)
    def test_old_rules_receive_inherit_defaults(self):
        old=copy.deepcopy(self.r);old.pop('account_settings')
        self.engine.db.execute('UPDATE rules SET config=?',(json.dumps(old),))
        self.assertEqual(self.engine.rule(self.id)[1]['account_settings']['ws_mode'],'inherit')
        self.assertEqual(self.engine.rules()[0]['config']['account_settings']['fingerprint_mode'],'inherit')
    def test_batch_freezes_import_settings(self):
        r=rule(account_settings={'ws_mode':'ctx_pool','fingerprint_mode':'device'})
        self.engine.purchase(self.id,r,1)
        self.engine.db.execute('UPDATE rules SET config=?',(json.dumps(rule(account_settings={'ws_mode':'off'})),))
        self.engine.deliveries();self.assertEqual(self.fake.rows[0]['extra']['openai_oauth_responses_websockets_v2_mode'],'ctx_pool')
    def test_extra_readback_mismatch_holds_purchase_gate(self):
        r=rule(account_settings={'fingerprint_mode':'full'})
        self.engine.purchase(self.id,r,1)
        original=self.fake.sub
        def sub(path,*args,**kw):
            result=original(path,*args,**kw)
            if path=='/accounts/900':result['extra']['codex_fingerprint_mode']='off'
            return result
        self.fake.sub=sub;self.engine.deliveries();self.assertEqual(self.engine.pending(),1)
        self.assertIn('IMPORT_READBACK_CODEX_FINGERPRINT_MODE',self.engine.state()['orders'][0]['error'])
    def test_import_settings_saved_roundtrip(self):
        r=rule(account_settings={'ws_mode':'passthrough','fingerprint_mode':'full'})
        self.engine.save(r,rid=self.id)
        self.assertEqual(self.engine.rule(self.id)[1]['account_settings'],r['account_settings'])


class HttpTests(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory();self.fake=Fake();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake)
        self.users={'admin-token':{'id':1,'role':'admin','status':'active'},'user-token':{'id':2,'role':'user','status':'active'}}
        def auth_call(target,path,bearer=None,**kw):
            self.assertEqual((target,path),('sub','/auth/me'))
            token=(bearer or '').removeprefix('Bearer ')
            if token not in self.users:raise app.Fault('TOKEN_EXPIRED',401)
            return copy.deepcopy(self.users[token])
        self.fake.call=auth_call
        self.server=app.Server(('127.0.0.1',0),app.handler(self.engine,{'admin_key':'fixture-key','secure_cookie':False}))
        self.thread=threading.Thread(target=self.server.serve_forever,daemon=True);self.thread.start()
        self.base='http://127.0.0.1:'+str(self.server.server_port)
        class NoRedirect(urllib.request.HTTPRedirectHandler):
            def redirect_request(self,*args,**kw):return None
        self.opener=urllib.request.build_opener(NoRedirect())
    def tearDown(self):
        self.server.shutdown();self.server.server_close();self.engine.db.close();self.temp.cleanup()
    def request(self,path,body=None,headers=None):
        h={'Content-Type':'application/json','X-Panel-Request':'1',**(headers or {})}
        req=urllib.request.Request(self.base+path,headers=h,data=json.dumps(body).encode() if body is not None else None)
        try:
            with self.opener.open(req) as r:return r.status,r.read().decode(),r.headers
        except urllib.error.HTTPError as e:return e.code,e.read().decode(),e.headers
    def session(self):
        status,_,h=self.request('/api/session',{}, {'Authorization':'Bearer admin-token'});self.assertEqual(status,200)
        return {'Cookie':h['Set-Cookie'].split(';')[0]}
    def test_anonymous_state_denied(self):
        self.assertEqual(self.request('/api/state')[0],401)
    def test_sub2_login_and_http_only_cookie(self):
        status,_,h=self.request('/api/session',{}, {'Authorization':'Bearer admin-token'})
        self.assertEqual(status,200);self.assertIn('HttpOnly',h['Set-Cookie']);self.assertIn('SameSite=Strict',h['Set-Cookie'])
        self.assertEqual(self.request('/api/state',headers={'Cookie':h['Set-Cookie'].split(';')[0]})[0],200)
    def test_key_login_removed_even_with_correct_key(self):
        self.assertEqual(self.request('/api/login',{'key':'fixture-key'})[0],404)
    def test_csrf_header_required(self):
        self.assertEqual(self.request('/api/session',{}, {'Authorization':'Bearer admin-token','X-Panel-Request':''})[0],403)
    def test_cross_origin_denied(self):
        self.assertEqual(self.request('/api/session',{}, {'Authorization':'Bearer admin-token','Origin':'https://foreign.invalid'})[0],403)
    def test_login_limit(self):
        for _ in range(20):self.request('/api/session',{}, {'Authorization':'Bearer admin-token'})
        self.assertEqual(self.request('/api/session',{}, {'Authorization':'Bearer admin-token'})[0],429)
    def test_source_file_not_served(self):
        self.assertEqual(self.request('/app.py',headers=self.session())[0],404)
    def test_save_via_http_remains_paused(self):
        h=self.session()|{'Idempotency-Key':'http-save-request-001'}
        status,body,_=self.request('/api/rules',rule(),h);self.assertEqual(status,201)
        self.assertEqual(self.engine.rule(json.loads(body)['id'])[0]['enabled'],0);self.assertEqual(self.fake.keys,[])
    def test_non_admin_jwt_denied(self):
        self.assertEqual(self.request('/api/state',headers={'Authorization':'Bearer user-token'})[0],403)
    def test_admin_jwt_accepted(self):
        self.assertEqual(self.request('/api/state',headers={'Authorization':'Bearer admin-token'})[0],200)
    def test_static_no_credentials(self):
        status,body,h=self.request('/',headers=self.session());self.assertEqual(status,200)
        self.assertNotIn('fixture-key',body);self.assertIn("frame-ancestors 'none'",h['Content-Security-Policy'])
    def test_logout_revokes_temporary_session(self):
        h=self.session();self.assertEqual(self.request('/api/logout',{},h)[0],200)
        self.assertEqual(self.request('/api/state',headers=h)[0],401)
    def test_anonymous_page_redirects_without_dashboard_html(self):
        status,body,h=self.request('/')
        self.assertEqual(status,303);self.assertEqual(h['Location'],app.LOGIN_URL);self.assertEqual(body,'')
    def test_index_html_also_guarded(self):
        self.assertEqual(self.request('/index.html')[0],303)
    def test_anonymous_workbench_assets_denied(self):
        for path in ('/app.js','/style.css'):
            self.assertEqual(self.request(path)[0],401)
    def test_ordinary_user_page_denied(self):
        status,body,h=self.request('/',headers={'Authorization':'Bearer user-token'})
        self.assertEqual(status,403);self.assertNotIn('SUPPLY CONSOLE',body)
    def test_ordinary_user_cannot_get_session(self):
        status,body,h=self.request('/api/session',{}, {'Authorization':'Bearer user-token'})
        self.assertEqual(status,403);self.assertNotIn('Set-Cookie',h)
    def test_admin_cookie_cannot_override_user_bearer(self):
        h=self.session()|{'Authorization':'Bearer user-token'}
        self.assertEqual(self.request('/api/state',headers=h)[0],403)
    def test_legacy_cookie_and_admin_key_rejected(self):
        h={'Cookie':'autosupply_session=legacy','x-api-key':'fixture-key'}
        self.assertEqual(self.request('/api/state',headers=h)[0],401)
    def test_role_demotion_immediately_revokes_cookie(self):
        h=self.session();self.users['admin-token']['role']='user'
        self.assertEqual(self.request('/api/state',headers=h)[0],403)
        self.assertEqual(self.request('/',headers=h)[0],303)
    def test_disabled_sub2_account_rejected(self):
        h=self.session();self.users['admin-token']['status']='disabled'
        self.assertEqual(self.request('/api/state',headers=h)[0],401)
    def test_native_token_revocation_rejects_cookie(self):
        h=self.session();del self.users['admin-token']
        self.assertEqual(self.request('/api/state',headers=h)[0],401)
    def test_auth_failure_is_closed(self):
        def down(*a,**kw):raise app.Fault('UPSTREAM_UNCERTAIN',502)
        self.fake.call=down
        self.assertEqual(self.request('/',headers={'Authorization':'Bearer admin-token'})[0],503)
    def test_native_backend_mode_user_denial_stays_403(self):
        def backend_only(*a,**kw):raise app.Fault('HTTP_403',403)
        self.fake.call=backend_only
        status,body,_=self.request('/api/state',headers={'Authorization':'Bearer user-token'})
        self.assertEqual(status,403);self.assertEqual(json.loads(body)['error'],'ADMIN_REQUIRED')
    def test_session_requires_bearer_not_just_cookie(self):
        self.assertEqual(self.request('/api/session',{},self.session())[0],401)
    def test_public_bridge_contains_no_business_or_key(self):
        status,body,h=self.request('/login-bridge.js')
        self.assertEqual(status,200);self.assertNotIn('fixture-key',body);self.assertNotIn('api/market',body)
    def test_anonymous_purchase_write_denied(self):
        self.assertEqual(self.request('/api/rules',rule())[0],401)
    def test_health_remains_available(self):
        self.assertEqual(self.request('/health')[0],200)
    def test_history_pages_require_admin(self):
        for path in ('/logs','/purchases'):
            self.assertEqual(self.request(path)[0],303)
            self.assertEqual(self.request(path,headers={'Authorization':'Bearer user-token'})[0],403)
            self.assertEqual(self.request(path,headers=self.session())[0],200)
    def test_history_apis_require_admin(self):
        for path in ('/api/logs','/api/purchases'):
            self.assertEqual(self.request(path)[0],401)
            self.assertEqual(self.request(path,headers={'Authorization':'Bearer user-token'})[0],403)
    def test_reading_logs_and_purchases_never_calls_market(self):
        h=self.session();self.fake.calls=[]
        self.assertEqual(self.request('/api/logs?page=1&page_size=10',headers=h)[0],200)
        self.assertEqual(self.request('/api/purchases?page=1',headers=h)[0],200)
        self.assertEqual(self.fake.calls,[])
    def test_only_entry_bridge_can_be_embedded(self):
        status,body,h=self.request('/entry')
        self.assertEqual(status,200);self.assertIn("frame-ancestors 'self'",h['Content-Security-Policy'])
        self.assertNotIn('运行概览',body)
        self.assertEqual(self.request('/menu-entry.js')[0],200)


class ExplainabilityTests(unittest.TestCase):
    setUp=EngineTests.setUp
    tearDown=EngineTests.tearDown
    def test_zero_accounts_can_trigger_first_purchase_without_concurrency(self):
        r=rule(sustain_seconds=0)
        o=app.observation(r,[],{},time.time())
        self.assertEqual(o['used'],0);self.assertEqual(o['quantity'],1)
        self.assertEqual([x['code'] for x in o['reasons']],['min_accounts'])
        self.engine.save(r,rid=self.id);self.engine.preview(self.id);self.engine.enable(self.id,True);self.engine.tick()
        self.assertEqual(len(self.fake.keys),1)
    def test_zero_minimum_and_zero_concurrency_do_not_buy_first(self):
        o=app.observation(rule(min_accounts=0),[],{},time.time());self.assertEqual(o['quantity'],0)
    def test_empty_pool_policy_blocks_bootstrap(self):
        o=app.observation(rule(allow_empty_pool_purchase=False),[],{},time.time())
        self.assertEqual(o['quantity'],0);self.assertEqual(o['reason'],'empty_pool_manual')
    def test_interval_empty_pool_policy_is_explicit(self):
        self.assertEqual(app.observation(rule(mode='interval'),[],{},time.time())['quantity'],1)
        self.assertEqual(app.observation(rule(mode='interval',allow_empty_pool_purchase=False),[],{},time.time())['quantity'],0)
    def test_concurrency_trigger_includes_observed_threshold(self):
        a=account();a['current_concurrency']=10
        o=app.observation(rule(),[a],{1:quota()},time.time())
        reason=next(x for x in o['reasons'] if x['code']=='concurrency')
        self.assertEqual((reason['used'],reason['target_percent'],reason['base_capacity']),(10,85,10))
    def test_near_expiry_reason_records_actual_minutes(self):
        a=account();a['expires_at']=time.time()+300
        o=app.observation(rule(),[a],{1:quota()},time.time())
        reason=next(x for x in o['reasons'] if x['code']=='expiry')
        self.assertEqual(reason['threshold'],7);self.assertAlmostEqual(reason['accounts'][0]['remaining_minutes'],5,places=1)
        self.assertIn('replacement_capacity',[x['code'] for x in o['reasons']])
    def test_low_quota_reason(self):
        q=quota();q['five_hour']['utilization']=90
        o=app.observation(rule(),[account()],{1:q},time.time())
        self.assertIn('five_quota',[x['code'] for x in o['reasons']])
    def test_purchase_trigger_is_persisted_before_timeout(self):
        o=app.observation(self.r,[],{},time.time());self.fake.fail_order=True
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1,o)
        first=self.engine.db.execute('SELECT trigger_json FROM batches').fetchone()[0]
        self.engine.deliveries();after=self.engine.db.execute('SELECT trigger_json FROM batches').fetchone()[0]
        self.assertEqual(first,after);self.assertTrue(json.loads(first)['first_purchase'])
    def test_legacy_orders_do_not_get_fabricated_reasons(self):
        self.engine.purchase(self.id,self.r,1)
        self.engine.db.execute('UPDATE batches SET trigger_json=NULL')
        row=self.engine.records('purchases',{})['items'][0]
        self.assertIsNone(row['trigger']);self.assertIn('config',row)
    def test_pagination_and_filter(self):
        for i in range(25):self.engine.event(self.id,'monitor_sample','sample '+str(i),{'used':i})
        page=self.engine.records('logs',{'page':['2'],'page_size':['10'],'action':['monitor_sample']})
        self.assertEqual((page['total'],page['page'],len(page['items'])),(25,2,10))
        self.assertEqual(page['items'][0]['data']['used'],14)
    def test_record_queries_are_parameterized(self):
        self.assertEqual(self.engine.records('logs',{'q':["' OR 1=1 --"]})['total'],0)
        with self.assertRaises(app.Fault):self.engine.records('logs',{'page':['0']})
        with self.assertRaises(app.Fault):self.engine.records('logs',{'from':['bad-date']})
    def test_monitor_refresh_never_buys_or_grants_preview(self):
        o=self.engine.monitor(self.id);self.assertEqual(o['quantity'],1)
        self.assertEqual(self.fake.keys,[]);self.assertEqual(self.engine.rule(self.id)[0]['preview_at'],0)
        with self.assertRaises(app.Fault):self.engine.enable(self.id,True)
    def test_monitoring_settings_do_not_enable_paused_rule(self):
        self.engine.monitoring_settings(self.id,{'check_seconds':45,'allow_empty_pool_purchase':False})
        row,r=self.engine.rule(self.id);self.assertFalse(row['enabled']);self.assertEqual(r['check_seconds'],45)
    def test_enabling_empty_pool_spend_on_active_rule_needs_confirmation(self):
        self.engine.monitoring_settings(self.id,{'allow_empty_pool_purchase':False})
        self.engine.preview(self.id);self.engine.enable(self.id,True)
        with self.assertRaises(app.Fault):self.engine.monitoring_settings(self.id,{'allow_empty_pool_purchase':True})
        self.engine.monitoring_settings(self.id,{'allow_empty_pool_purchase':True,'spending_accepted':True})
        self.assertTrue(self.engine.rule(self.id)[0]['enabled'])
    def test_monitoring_interval_is_checked(self):
        for n in (0,9,3601,'30',True):
            with self.assertRaises(app.Fault):self.engine.monitoring_settings(self.id,{'check_seconds':n})
    def test_pending_delivery_still_samples_without_new_purchase(self):
        self.engine.preview(self.id);self.engine.enable(self.id,True);self.engine.purchase(self.id,self.r,1)
        original=self.fake.market
        self.fake.market=lambda p,*a,**kw:{'can_download_json':False} if p.endswith('/status') else original(p,*a,**kw)
        self.engine.tick();row,_=self.engine.rule(self.id);o=json.loads(row['preview'])
        self.assertEqual(o['reason'],'waiting_delivery');self.assertEqual(o['quantity'],0);self.assertGreater(row['last_sample_at'],0)
        self.assertEqual(len(self.fake.keys),1)
    def test_delivery_is_exactly_two_hours_not_receipt_or_import(self):
        delivered=time.time()-600
        d={'timing':{'supply':{'started_at':delivered},'receipt':{'started_at':time.time()}}}
        start,end=app.delivery_lease(d,{})
        self.assertEqual(start,delivered);self.assertEqual(end,delivered+7200)
    def test_missing_delivery_time_never_uses_download_time(self):
        with self.assertRaises(app.Fault):app.delivery_lease({'timing':{'receipt':{'started_at':time.time()}}},{})
    def test_delayed_download_does_not_extend_native_expiry(self):
        self.fake.delivery_time=time.time()-600
        self.engine.purchase(self.id,self.r,1);self.engine.deliveries()
        self.assertEqual(self.fake.rows[0]['expires_at'],int(self.fake.delivery_time+7200))
    def test_already_expired_delivery_is_not_imported(self):
        self.fake.delivery_time=time.time()-7201
        self.engine.purchase(self.id,self.r,1);self.engine.deliveries()
        self.assertEqual(self.fake.creates,0);self.assertEqual(self.engine.pending(),1)
    def test_log_and_purchase_filters_preserve_trigger_data(self):
        o=app.observation(self.r,[],{},time.time());self.engine.purchase(self.id,self.r,1,o)
        row=self.engine.records('purchases',{'reason':['min_accounts']})
        self.assertEqual(row['total'],1);self.assertTrue(row['items'][0]['trigger']['first_purchase'])
        self.assertEqual(self.engine.records('purchases',{'reason':['expiry']})['total'],0)

    def test_purchase_search_finds_order_id(self):
        self.engine.purchase(self.id,self.r,1)
        oid=self.engine.db.execute('SELECT id FROM orders').fetchone()[0]
        self.assertEqual(self.engine.records('purchases',{'q':[oid]})['total'],1)
        self.assertEqual(self.engine.records('purchases',{'q':["' OR 1=1 --"]})['total'],0)


class RetryTests(unittest.TestCase):
    setUp=EngineTests.setUp
    tearDown=EngineTests.tearDown

    def activate(self):
        self.r=rule(sustain_seconds=0)
        self.engine.save(self.r,rid=self.id);self.engine.preview(self.id);self.engine.enable(self.id,True)

    def busy_plans(self,code='DATABASE_BUSY',status=503,retry_after=0):
        original=self.fake.market
        def market(path,*args,**kw):
            if path=='/plans':raise app.Fault(code,status,{'target':'market','method':'GET','path':path,'http_status':status},retry_after)
            return original(path,*args,**kw)
        self.fake.market=market
        return original

    def test_transient_and_permanent_classification(self):
        for code,status in [('DATABASE_BUSY',409),('UPSTREAM_UNCERTAIN',502),('HTTP_429',429),('HTTP_524',524),('HTTP_500',500),('PURCHASE_RESPONSE_UNCERTAIN',409)]:
            self.assertTrue(app.transient_fault(app.Fault(code,status)))
        for code,status in [('HTTP_401',401),('INSUFFICIENT_BALANCE',402),('PRICE_CHANGED_CONFIRM',409),('IMPORT_RESULT_UNCERTAIN_REVIEW_REQUIRED',409),('UPSTREAM_REDIRECT_REJECTED',502),('UPSTREAM_RESPONSE_TOO_LARGE',502)]:
            self.assertFalse(app.transient_fault(app.Fault(code,status)))

    def test_retry_after_numeric_http_date_and_invalid(self):
        self.assertEqual(app.retry_after_seconds('120'),120)
        self.assertEqual(app.retry_after_seconds('Thu, 01 Jan 1970 00:02:00 GMT',now=60),60)
        for value in ('nan','infinity','broken','-5',None):self.assertEqual(app.retry_after_seconds(value),0)
        self.assertEqual(app.retry_after_seconds('999999'),86400)

    def test_client_captures_status_path_and_retry_after_not_query_or_secrets(self):
        client=app.Client({'market_url':'https://market.invalid','market_key':'fixture-secret'})
        class Broken:
            def open(self,req,**kw):raise urllib.error.HTTPError(req.full_url,503,'busy',{'Retry-After':'90'},io.BytesIO(b'{"error":{"code":"DATABASE_BUSY"}}'))
        client.opener=Broken()
        with self.assertRaises(app.Fault) as raised:client.market('/plans?token=do-not-record')
        e=raised.exception;self.assertEqual(e.code,'DATABASE_BUSY');self.assertEqual(e.retry_after,90)
        self.assertEqual(e.context,{'target':'market','method':'GET','path':'/plans','http_status':503})
        self.assertNotIn('fixture-secret',json.dumps(e.context));self.assertNotIn('do-not-record',json.dumps(e.context))

    def test_incomplete_network_response_is_retryable(self):
        client=app.Client({'market_url':'https://market.invalid','market_key':'fixture-secret'})
        class Broken:
            def open(self,*a,**kw):raise app.http.client.IncompleteRead(b'partial',10)
        client.opener=Broken()
        with self.assertRaises(app.Fault) as raised:client.market('/orders')
        self.assertTrue(app.transient_fault(raised.exception));self.assertIsNone(raised.exception.context['http_status'])

    def test_database_busy_keeps_rule_enabled_and_logs_schedule(self):
        self.activate();self.busy_plans();before=time.time();self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertEqual(row['enabled'],1);self.assertEqual(row['retry_count'],1);self.assertEqual(row['retry_error'],'DATABASE_BUSY')
        self.assertGreaterEqual(row['retry_at'],before+30);self.assertEqual(row['shortage_at'],0);self.assertEqual(row['error'],'')
        event=self.engine.records('logs',{'action':['retry_scheduled']})['items'][0]
        self.assertEqual(event['display_level'],'warn');self.assertEqual(event['data']['retry_count'],1)
        self.assertEqual(event['data']['path'],'/plans');self.assertEqual(event['data']['retry_at'],row['retry_at']);self.assertEqual(self.fake.keys,[])

    def test_no_calls_or_duplicate_logs_before_retry_due(self):
        self.activate();self.busy_plans();self.engine.tick();self.fake.calls=[]
        count=self.engine.records('logs',{})['total'];self.engine.tick()
        self.assertEqual(self.fake.calls,[]);self.assertEqual(self.engine.records('logs',{})['total'],count)

    def test_exponential_backoff_caps_at_five_minutes(self):
        self.activate();self.busy_plans()
        for count,delay in enumerate((30,60,120,240,300,300),1):
            self.engine.db.execute('UPDATE rules SET retry_at=0,last_check=0')
            self.engine.tick();row,_=self.engine.rule(self.id)
            self.assertEqual(row['retry_count'],count)
            event=self.engine.records('logs',{'action':['retry_scheduled']})['items'][0]
            self.assertEqual(event['data']['delay_seconds'],delay);self.assertTrue(row['enabled'])

    def test_retry_after_is_honored_above_backoff_cap(self):
        self.activate();self.busy_plans('HTTP_429',429,retry_after=900);before=time.time();self.engine.tick()
        row,_=self.engine.rule(self.id);self.assertGreaterEqual(row['retry_at'],before+900)

    def test_rule_backoff_persists_across_restart(self):
        self.activate();self.busy_plans();self.engine.tick();before=dict(self.engine.rule(self.id)[0])
        self.engine.db.close();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake);self.fake.calls=[];self.engine.tick()
        after=self.engine.rule(self.id)[0];self.assertEqual(after['retry_at'],before['retry_at']);self.assertEqual(after['retry_count'],1);self.assertEqual(self.fake.calls,[])

    def test_manual_pause_cancels_rule_retry_without_auto_resume(self):
        self.activate();original=self.busy_plans();self.engine.tick();self.engine.pause(self.id);self.fake.market=original;self.engine.tick()
        row,_=self.engine.rule(self.id);self.assertFalse(row['enabled']);self.assertEqual(row['retry_at'],0);self.assertEqual(self.fake.keys,[])

    def test_monitoring_settings_do_not_bypass_backoff(self):
        self.activate();self.busy_plans();self.engine.tick();deadline=self.engine.rule(self.id)[0]['retry_at']
        self.engine.monitoring_settings(self.id,{'check_seconds':10});self.fake.calls=[];self.engine.tick()
        self.assertEqual(self.engine.rule(self.id)[0]['retry_at'],deadline);self.assertEqual(self.fake.calls,[])

    def test_manual_monitor_does_not_clear_purchase_retry(self):
        self.activate();self.busy_plans();self.engine.tick();deadline=self.engine.rule(self.id)[0]['retry_at'];self.engine.monitor(self.id)
        self.assertEqual(self.engine.rule(self.id)[0]['retry_at'],deadline);self.assertEqual(self.fake.keys,[])

    def test_recovery_resamples_and_does_not_buy_stale_shortage(self):
        self.activate();original=self.busy_plans();self.engine.tick();self.fake.market=original
        self.fake.rows=[{**account(),'current_concurrency':0}];self.engine.db.execute('UPDATE rules SET retry_at=0');self.engine.tick()
        row,_=self.engine.rule(self.id);self.assertTrue(row['enabled']);self.assertEqual(row['retry_count'],0);self.assertEqual(self.fake.keys,[])
        self.assertEqual(json.loads(row['preview'])['quantity'],0)
        self.assertEqual(self.engine.records('logs',{'action':['retry_recovered']})['items'][0]['data']['resolution'],'no_demand')

    def test_zero_shortage_does_not_call_market_environment(self):
        self.activate();self.fake.rows=[{**account(),'current_concurrency':0}];self.busy_plans();self.fake.calls=[];self.engine.tick()
        self.assertTrue(self.engine.rule(self.id)[0]['enabled']);self.assertFalse(any(c[0]=='market' for c in self.fake.calls))

    def test_permanent_error_after_retry_still_pauses(self):
        self.activate();original=self.busy_plans();self.engine.tick();self.fake.market=original
        self.fake.market=lambda p,*a,**kw: {'item':{'price_cents':999,'can_order':True}} if p.startswith('/products/') else original(p,*a,**kw)
        self.engine.db.execute('UPDATE rules SET retry_at=0');self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertFalse(row['enabled']);self.assertEqual(row['error'],'PRICE_CHANGED_CONFIRM');self.assertEqual(row['retry_count'],0)

    def test_monitor_timeout_keeps_enabled_and_waits(self):
        self.activate();original=self.fake.accounts
        self.fake.accounts=lambda *a,**kw: (_ for _ in ()).throw(app.Fault('UPSTREAM_UNCERTAIN',502))
        self.engine.tick();row,_=self.engine.rule(self.id);self.assertTrue(row['enabled']);self.assertEqual(row['retry_count'],1)
        self.assertEqual(row['last_monitor_error'],'UPSTREAM_UNCERTAIN');self.fake.accounts=original

    def test_wallet_timeout_has_no_batch_until_retry(self):
        self.activate();original=self.fake.market
        def market(p,*a,**kw):
            if p=='/wallet':raise app.Fault('UPSTREAM_UNCERTAIN',502)
            return original(p,*a,**kw)
        self.fake.market=market;self.engine.tick()
        self.assertTrue(self.engine.rule(self.id)[0]['enabled']);self.assertEqual(self.engine.pending(),0);self.assertEqual(self.fake.keys,[])

    def test_post_accepted_response_lost_restart_charges_and_imports_once(self):
        self.activate();original=self.fake.market;charged={}
        def market(p,method='GET',body=None,idem=None):
            if p=='/orders' and method=='POST':
                if idem not in charged:
                    charged[idem]=original(p,method,body,idem)
                    raise app.Fault('UPSTREAM_UNCERTAIN',502,{'target':'market','method':'POST','path':'/orders','http_status':None})
                self.fake.keys.append((idem,copy.deepcopy(body)));return copy.deepcopy(charged[idem])
            return original(p,method,body,idem)
        self.fake.market=market;self.engine.tick()
        batch=dict(self.engine.db.execute('SELECT * FROM batches').fetchone());self.assertEqual(batch['state'],'requesting');self.assertEqual(batch['retry_count'],1)
        self.assertTrue(self.engine.rule(self.id)[0]['enabled']);self.assertEqual(self.engine.spent(self.id),100)
        self.engine.db.close();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake);self.engine.tick()
        self.assertEqual(len(self.fake.keys),1)
        self.engine.db.execute('UPDATE batches SET retry_at=0');self.engine.tick()
        after=dict(self.engine.db.execute('SELECT * FROM batches').fetchone())
        self.assertEqual(after['id'],batch['id']);self.assertEqual(after['body'],batch['body']);self.assertEqual(after['trigger_json'],batch['trigger_json'])
        self.assertEqual(len(charged),1);self.assertEqual(len(self.fake.keys),2);self.assertEqual(self.fake.keys[0],self.fake.keys[1])
        self.assertEqual(self.fake.creates,1);self.assertEqual(self.engine.pending(),0);self.assertEqual(self.engine.spent(self.id),100)

    def test_paid_delivery_timeout_never_reposts_order(self):
        self.activate();self.engine.purchase(self.id,self.r,1);original=self.fake.market
        def market(p,*a,**kw):
            if p.endswith('/status'):raise app.Fault('UPSTREAM_UNCERTAIN',502)
            return original(p,*a,**kw)
        self.fake.market=market;self.engine.deliveries();batch=self.engine.db.execute('SELECT * FROM batches').fetchone()
        self.assertEqual(batch['state'],'delivering');self.assertEqual(batch['retry_count'],1);self.assertTrue(self.engine.rule(self.id)[0]['enabled'])
        self.fake.market=original;self.engine.deliveries();self.assertEqual(self.fake.creates,0)
        self.engine.db.execute('UPDATE batches SET retry_at=0');self.engine.deliveries()
        self.assertEqual(len(self.fake.keys),1);self.assertEqual(self.fake.creates,1);self.assertEqual(self.engine.pending(),0)

    def test_native_create_timeout_restart_only_reconciles(self):
        self.activate();self.engine.purchase(self.id,self.r,1);self.fake.fail_create=True;self.engine.deliveries()
        self.assertEqual(self.engine.state()['orders'][0]['state'],'import_unknown')
        self.engine.db.close();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake)
        self.engine.db.execute('UPDATE batches SET retry_at=0');self.engine.deliveries()
        self.assertEqual(self.fake.creates,1);self.assertEqual(len(self.fake.keys),1);self.assertEqual(self.engine.pending(),0)

    def test_paid_batch_retry_survives_manual_rule_pause(self):
        self.activate();self.fake.fail_order=True
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        deadline=self.engine.db.execute('SELECT retry_at FROM batches').fetchone()[0];self.engine.pause(self.id)
        self.assertEqual(self.engine.db.execute('SELECT retry_at FROM batches').fetchone()[0],deadline)
        self.engine.db.execute('UPDATE batches SET retry_at=0');self.engine.tick()
        self.assertFalse(self.engine.rule(self.id)[0]['enabled']);self.assertEqual(self.engine.pending(),0);self.assertEqual(self.fake.keys[0],self.fake.keys[1])

    def test_purchase_records_expose_retry_metadata_without_body_secrets(self):
        self.fake.fail_order=True
        with self.assertRaises(app.Fault):self.engine.purchase(self.id,self.r,1)
        item=self.engine.records('purchases',{})['items'][0]
        self.assertEqual(item['retry_count'],1);self.assertGreater(item['retry_at'],time.time());self.assertEqual(item['retry_error'],'UPSTREAM_UNCERTAIN')
        self.assertNotIn('body',item);self.assertNotIn('fixture-token',json.dumps(item))

    def test_continuous_observation_does_not_reset_failure_count(self):
        self.activate();self.engine.monitoring_settings(self.id,{'check_seconds':30})
        row,r=self.engine.rule(self.id);r['sustain_seconds']=60
        self.engine.db.execute('UPDATE rules SET config=?,shortage_at=?',(json.dumps(r),time.time()-61))
        self.busy_plans();self.engine.tick();self.assertEqual(self.engine.rule(self.id)[0]['retry_count'],1)
        self.engine.db.execute('UPDATE rules SET retry_at=0');self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertEqual(row['retry_count'],1);self.assertGreater(row['retry_at'],time.time()+59)
        self.engine.db.execute('UPDATE rules SET retry_at=0,shortage_at=?',(time.time()-61,));self.engine.tick()
        self.assertEqual(self.engine.rule(self.id)[0]['retry_count'],2)

    def test_retry_deadline_overrides_long_normal_sampling_interval(self):
        self.activate();self.engine.monitoring_settings(self.id,{'check_seconds':3600});self.busy_plans();self.engine.tick()
        self.engine.db.execute('UPDATE rules SET retry_at=0');self.engine.tick()
        self.assertEqual(self.engine.rule(self.id)[0]['retry_count'],2)

    def test_definitive_purchase_auth_error_does_not_retry_or_hold_budget(self):
        self.activate();original=self.fake.market
        def market(p,method='GET',*a,**kw):
            if p=='/orders' and method=='POST':raise app.Fault('HTTP_401',401)
            return original(p,method,*a,**kw)
        self.fake.market=market;self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertFalse(row['enabled']);self.assertEqual(row['error'],'HTTP_401');self.assertEqual(row['retry_count'],0)
        self.assertEqual(self.engine.spent(self.id),0);self.assertEqual(self.engine.pending(),0)
        self.assertEqual(self.engine.db.execute('SELECT retry_count FROM batches').fetchone()[0],0)

    def test_retry_columns_added_without_changing_rule_or_paid_batch(self):
        self.engine.purchase(self.id,self.r,1);batch=dict(self.engine.db.execute('SELECT * FROM batches').fetchone())
        for table in ('rules','batches'):
            for column in ('retry_count','retry_at','retry_error','retry_context'):
                self.engine.db.execute('ALTER TABLE '+table+' DROP COLUMN '+column)
        self.engine.db.close();self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake)
        self.assertEqual(self.engine.rule(self.id)[0]['retry_count'],0)
        after=dict(self.engine.db.execute('SELECT * FROM batches').fetchone())
        for field in ('id','body','config','cost','trigger_json','state'):self.assertEqual(after[field],batch[field])


class MerchantWaitTests(unittest.TestCase):
    tearDown=EngineTests.tearDown
    def setUp(self):
        EngineTests.setUp(self);self.product={'price_cents':100,'can_order':True,'active':True,'service_status':'active','expires_at':0,'title':'Test product'};self.steps=[]
        original=self.fake.market
        def market(p,method='GET',body=None,idem=None):
            if p.startswith('/products/'):
                self.steps.append('product');return {'item':copy.deepcopy(self.product)}
            return original(p,method,body,idem)
        self.fake.market=market;accounts=self.fake.accounts
        def sample(*a,**kw):self.steps.append('sample');return accounts(*a,**kw)
        self.fake.accounts=sample
        self.r=rule(sustain_seconds=0);self.engine.save(self.r,rid=self.id);self.engine.preview(self.id);self.engine.enable(self.id,True);self.steps=[]
    def paused_product(self):self.product.update(can_order=False,service_status='paused',service_label='暂停接单')
    def start_wait(self):self.paused_product();self.engine.tick()
    def due(self):self.engine.db.execute('UPDATE rules SET merchant_wait_until=0')
    def restored(self):self.product.update(can_order=True,service_status='active')

    def test_paused_seller_keeps_enabled_and_waits_five_minutes(self):
        before=time.time();self.start_wait();row,_=self.engine.rule(self.id)
        self.assertTrue(row['enabled']);self.assertEqual(row['merchant_wait_count'],1);self.assertGreaterEqual(row['merchant_wait_until'],before+300)
        self.assertEqual(row['error'],'');self.assertEqual(row['shortage_at'],0);self.assertEqual(self.fake.keys,[])
        data=self.engine.records('logs',{'action':['merchant_wait']})['items'][0]['data']
        self.assertEqual(data['wait_reason'],'merchant_paused');self.assertEqual(data['next_check_at'],row['merchant_wait_until'])

    def test_no_calls_or_log_spam_before_next_check(self):
        self.start_wait();self.steps=[];count=self.engine.records('logs',{})['total'];self.engine.tick()
        self.assertEqual(self.steps,[]);self.assertEqual(count,self.engine.records('logs',{})['total'])

    def test_still_paused_only_checks_product_not_concurrency(self):
        self.start_wait();self.due();self.steps=[];before=time.time();self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertEqual(self.steps,['product']);self.assertTrue(row['enabled']);self.assertEqual(row['merchant_wait_count'],2)
        self.assertGreaterEqual(row['merchant_wait_until'],before+300);self.assertEqual(self.fake.keys,[])

    def test_restored_same_price_resamples_before_new_purchase(self):
        self.start_wait();self.restored();self.due();self.steps=[];self.engine.tick()
        self.assertEqual(self.steps[:2],['product','sample']);self.assertEqual(len(self.fake.keys),1)
        self.assertEqual(self.engine.rule(self.id)[0]['merchant_wait_count'],0);self.assertEqual(self.engine.pending(),1)
        self.engine.tick();self.assertEqual(len(self.fake.keys),1)

    def test_restored_no_deficit_never_uses_old_shortage(self):
        self.start_wait();self.assertEqual(json.loads(self.engine.rule(self.id)[0]['preview'])['suggested_quantity'],1)
        self.restored();self.fake.rows=[{**account(),'current_concurrency':0}];self.due();self.steps=[];self.engine.tick()
        self.assertEqual(self.steps,['product','sample']);self.assertEqual(self.fake.keys,[])
        row,_=self.engine.rule(self.id);self.assertTrue(row['enabled']);self.assertEqual(json.loads(row['preview'])['quantity'],0)

    def test_price_change_stops_before_concurrency_read(self):
        self.start_wait();self.restored();self.product['price_cents']=101;self.due();self.steps=[];self.engine.tick()
        row,_=self.engine.rule(self.id);self.assertFalse(row['enabled']);self.assertEqual(row['error'],'PRICE_CHANGED_CONFIRM')
        self.assertEqual(self.steps,['product']);self.assertEqual(row['merchant_wait_count'],0);self.assertEqual(self.fake.keys,[])

    def test_price_change_while_still_paused_requires_confirmation(self):
        self.start_wait();self.product['price_cents']=99;self.due();self.engine.tick()
        self.assertEqual(self.engine.rule(self.id)[0]['error'],'PRICE_CHANGED_CONFIRM');self.assertEqual(self.fake.keys,[])

    def test_downlisted_product_is_not_a_seller_pause(self):
        self.paused_product();self.product['active']=False;self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertFalse(row['enabled']);self.assertEqual(row['error'],'PRODUCT_NOT_ORDERABLE');self.assertEqual(row['merchant_wait_count'],0)

    def test_expired_product_is_not_a_seller_pause(self):
        self.paused_product();self.product['expires_at']=time.time()-10;self.engine.tick()
        self.assertEqual(self.engine.rule(self.id)[0]['error'],'PRODUCT_NOT_ORDERABLE')

    def test_missing_can_order_never_treated_as_resale(self):
        self.start_wait();self.product.pop('can_order');self.due();self.engine.tick()
        self.assertFalse(self.engine.rule(self.id)[0]['enabled']);self.assertEqual(self.fake.keys,[])

    def test_wait_persists_across_restart(self):
        self.start_wait();before=dict(self.engine.rule(self.id)[0]);self.engine.db.close()
        self.engine=app.Engine(str(Path(self.temp.name)/'state.db'),self.fake);self.steps=[];self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertEqual(row['merchant_wait_until'],before['merchant_wait_until']);self.assertEqual(self.steps,[]);self.assertTrue(row['enabled'])

    def test_manual_pause_stays_paused_after_seller_returns(self):
        self.start_wait();self.engine.pause(self.id);self.restored();self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertFalse(row['enabled']);self.assertEqual(row['merchant_wait_count'],0);self.assertEqual(self.fake.keys,[])

    def test_monitoring_settings_do_not_bypass_seller_wait(self):
        self.start_wait();deadline=self.engine.rule(self.id)[0]['merchant_wait_until'];self.engine.monitoring_settings(self.id,{'check_seconds':10})
        self.steps=[];self.engine.tick();self.assertEqual(self.steps,[]);self.assertEqual(self.engine.rule(self.id)[0]['merchant_wait_until'],deadline)

    def test_readonly_monitor_does_not_shift_next_check(self):
        self.start_wait();deadline=self.engine.rule(self.id)[0]['merchant_wait_until'];self.engine.monitor(self.id)
        self.assertEqual(self.engine.rule(self.id)[0]['merchant_wait_until'],deadline);self.assertEqual(self.fake.keys,[])

    def test_network_error_during_seller_check_still_waits_five_minutes(self):
        self.start_wait();original=self.fake.market
        def down(p,*a,**kw):
            if p.startswith('/products/'):raise app.Fault('UPSTREAM_UNCERTAIN',502)
            return original(p,*a,**kw)
        self.fake.market=down;self.due();before=time.time();self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertTrue(row['enabled']);self.assertEqual(row['retry_count'],0);self.assertGreaterEqual(row['merchant_wait_until'],before+300)
        self.assertEqual(json.loads(row['merchant_wait_context'])['last_error'],'UPSTREAM_UNCERTAIN');self.assertEqual(self.fake.keys,[])

    def test_paused_preview_does_not_enable_until_explicit_confirmation(self):
        self.engine.pause(self.id);self.paused_product();o=self.engine.preview(self.id)
        self.assertEqual(o['quantity'],0);self.assertIn('merchant_paused',o);self.assertFalse(self.engine.rule(self.id)[0]['enabled'])
        with self.assertRaises(app.Fault):self.engine.enable(self.id,False)
        self.engine.enable(self.id,True);row,_=self.engine.rule(self.id);self.assertTrue(row['enabled']);self.assertGreater(row['merchant_wait_until'],time.time())

    def test_preview_does_not_clear_or_extend_active_wait(self):
        self.start_wait();deadline=self.engine.rule(self.id)[0]['merchant_wait_until'];self.engine.preview(self.id)
        self.assertEqual(self.engine.rule(self.id)[0]['merchant_wait_until'],deadline)

    def test_explicit_migration_only_resumes_product_error(self):
        self.engine.db.execute("UPDATE rules SET enabled=0,error='PRODUCT_NOT_ORDERABLE'");self.engine.event(self.id,'paused_error','PRODUCT_NOT_ORDERABLE');self.paused_product()
        self.assertTrue(self.engine.resume_product_paused_rule(self.id));row,_=self.engine.rule(self.id)
        self.assertTrue(row['enabled']);self.assertGreater(row['merchant_wait_until'],time.time()+299);self.assertEqual(self.fake.keys,[])

    def test_explicit_migration_does_not_override_later_manual_pause(self):
        self.engine.db.execute("UPDATE rules SET enabled=0,error='PRODUCT_NOT_ORDERABLE'");self.engine.event(self.id,'paused_error','PRODUCT_NOT_ORDERABLE');self.engine.pause(self.id)
        self.assertFalse(self.engine.resume_product_paused_rule(self.id));self.assertFalse(self.engine.rule(self.id)[0]['enabled'])

    def test_explicit_migration_does_not_override_price_change(self):
        self.engine.db.execute("UPDATE rules SET enabled=0,error='PRODUCT_NOT_ORDERABLE'");self.engine.event(self.id,'paused_error','PRODUCT_NOT_ORDERABLE');self.product['price_cents']=101
        with self.assertRaises(app.Fault):self.engine.resume_product_paused_rule(self.id)
        self.assertFalse(self.engine.rule(self.id)[0]['enabled'])

    def test_repaused_during_final_preflight_never_posts(self):
        self.start_wait();self.restored();self.due();original=self.fake.market;checks=[]
        def market(p,*a,**kw):
            if p.startswith('/products/'):
                checks.append(p)
                if len(checks)==2:self.paused_product()
            return original(p,*a,**kw)
        self.fake.market=market;self.engine.tick()
        self.assertTrue(self.engine.rule(self.id)[0]['enabled']);self.assertEqual(self.engine.rule(self.id)[0]['merchant_wait_count'],1);self.assertEqual(self.fake.keys,[])

    def test_explicit_post_rejection_waits_and_resamples_not_replays(self):
        original=self.fake.market;attempts=[]
        def market(p,method='GET',body=None,idem=None):
            if p=='/orders' and method=='POST':
                attempts.append(idem);self.paused_product();raise app.Fault('PRODUCT_NOT_ORDERABLE',409)
            return original(p,method,body,idem)
        self.fake.market=market;self.engine.tick();row,_=self.engine.rule(self.id)
        self.assertTrue(row['enabled']);self.assertEqual(row['merchant_wait_count'],1);self.assertEqual(self.engine.pending(),0);self.assertEqual(self.engine.spent(self.id),0)
        self.assertEqual(self.engine.db.execute('SELECT state FROM batches').fetchone()[0],'rejected')
        self.fake.market=original;self.restored();self.fake.rows=[{**account(),'current_concurrency':0}];self.due();self.engine.tick()
        self.assertEqual(len(attempts),1);self.assertEqual(self.fake.keys,[])

    def test_seller_wait_deadline_overrides_long_sampling_interval(self):
        self.start_wait();self.engine.monitoring_settings(self.id,{'check_seconds':3600});self.restored();self.due();self.steps=[];self.engine.tick()
        self.assertEqual(self.steps[:2],['product','sample']);self.assertEqual(len(self.fake.keys),1)

    def test_price_rechecked_again_immediately_before_post(self):
        self.start_wait();self.restored();self.due();original=self.fake.market;checks=[]
        def market(p,*a,**kw):
            if p.startswith('/products/'):
                checks.append(p)
                if len(checks)==2:self.product['price_cents']=101
            return original(p,*a,**kw)
        self.fake.market=market;self.engine.tick()
        self.assertEqual(self.engine.rule(self.id)[0]['error'],'PRICE_CHANGED_CONFIRM');self.assertEqual(self.fake.keys,[])

    def test_auth_failure_during_resale_check_does_not_buy(self):
        self.start_wait();self.due();original=self.fake.market
        def denied(p,*a,**kw):
            if p.startswith('/products/'):raise app.Fault('HTTP_403',403)
            return original(p,*a,**kw)
        self.fake.market=denied;self.engine.tick();self.assertFalse(self.engine.rule(self.id)[0]['enabled']);self.assertEqual(self.fake.keys,[])

    def test_expired_or_downlisted_true_flag_still_blocked(self):
        for values in ({'active':False},{'expires_at':time.time()-1}):
            with self.subTest(values=values):
                original=dict(self.product);self.product.update(values)
                with self.assertRaises(app.Fault):self.engine.check_product(self.r)
                self.product=original


if __name__ == '__main__':
    unittest.main(verbosity=2)
