#!/usr/bin/env python3
"""Persistent, single-writer replenishment sidecar. Python standard library only."""
import argparse
import concurrent.futures
import contextlib
import datetime as dt
from email.utils import parsedate_to_datetime
import hashlib
import http.client
import http.cookies
import http.server
import json
import math
import os
from pathlib import Path
import re
import secrets
import sqlite3
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

VERSION = '1.5.0'
ACCOUNT_LEASE_SECONDS = 7200
MERCHANT_CHECK_SECONDS = 300
RETRY_BASE_SECONDS = 30
RETRY_MAX_SECONDS = 300
RETRY_HTTP_STATUSES = {408, 425, 429, 500, 502, 503, 504, 520, 521, 522, 523, 524}
LOGIN_URL = '/login?redirect=%2Fadmin%2Fdashboard&auto_supply=1'
CST = dt.timezone(dt.timedelta(hours=8))
IMPORT_DEFAULTS = dict(ws_mode='inherit', fingerprint_mode='inherit',
    passthrough='inherit', flatten_namespaces='inherit', codex_cli_only='inherit',
    allow_app_server='inherit', long_context_billing='inherit', compact_mode='inherit',
    load_factor=None, auto_pause_on_expired=True, validity_minutes=0, model_mapping={},
    compact_model_mapping={})
IMPORT_BOOL_KEYS = dict(passthrough='openai_passthrough',
    flatten_namespaces='openai_responses_flatten_namespaces', codex_cli_only='codex_cli_only',
    allow_app_server='codex_cli_only_allow_app_server', long_context_billing='openai_long_context_billing_enabled')
DEFAULTS = dict(name='智能补号规则', product_id='', unit_price_cents=0,
    mode='concurrency', group_id=53, destination_groups=[53], target_percent=85,
    new_capacity=150, five_threshold=20, seven_threshold=15, remaining_minutes=7,
    min_accounts=1, max_accounts=0, batch_limit=1, daily_budget_cents=10000,
    cooldown_seconds=300, sustain_seconds=60, check_seconds=30,
    interval_minutes=120, hours_start=0, hours_end=0, ip_strategy='least_used',
    proxy_id=None, proxy_pool=[], priority=1, rate_multiplier=1, models=[],
    account_settings=IMPORT_DEFAULTS, allow_empty_pool_purchase=True)


class Fault(Exception):
    def __init__(self, code, status=409, context=None, retry_after=0):
        self.code, self.status = code, status
        self.context = dict(context or {})
        self.retry_after = retry_after
        super().__init__(code)


def transient_fault(error):
    if error.code in ('UPSTREAM_REDIRECT_REJECTED', 'UPSTREAM_RESPONSE_TOO_LARGE'):
        return False
    if error.status in (401, 402, 403, 404, 410, 422):
        return False
    return error.code in ('DATABASE_BUSY', 'UPSTREAM_UNCERTAIN', 'PURCHASE_RESPONSE_UNCERTAIN',
        'MONITOR_SNAPSHOT_STALE', 'ACCOUNT_SNAPSHOT_STALE') or error.status in RETRY_HTTP_STATUSES


def retry_after_seconds(value, now=None):
    if not value:
        return 0
    try:
        try:seconds=float(value)
        except (ValueError, TypeError):seconds=parsedate_to_datetime(value).timestamp()-(time.time() if now is None else now)
        return min(86400, max(0, seconds)) if math.isfinite(seconds) else 0
    except (ValueError, TypeError, OverflowError):
        return 0


def stamp(value):
    if value in (None, '', 0):
        return None
    try:
        if isinstance(value, (int, float)):
            return float(value)
        return dt.datetime.fromisoformat(value.replace('Z', '+00:00')).timestamp()
    except (ValueError, TypeError):
        raise Fault('INVALID_TIMESTAMP')


def number(v):
    return type(v) in (int, float) and math.isfinite(v)


def config_defaults(raw):
    return {**DEFAULTS, **raw, 'account_settings':{**IMPORT_DEFAULTS, **raw.get('account_settings', {})}}


def validate_import(raw):
    if not isinstance(raw, dict) or set(raw) - set(IMPORT_DEFAULTS):
        raise Fault('INVALID_ACCOUNT_SETTINGS', 422)
    s = {**IMPORT_DEFAULTS, **raw}
    for key, choices in dict(ws_mode=('inherit','off','ctx_pool','passthrough','http_bridge'),
        fingerprint_mode=('inherit','off','device','session','full'),
        compact_mode=('inherit','auto','force_on','force_off'),
        **{k:('inherit','enabled','disabled') for k in IMPORT_BOOL_KEYS}).items():
        if s[key] not in choices:
            raise Fault('INVALID_IMPORT_' + key.upper(), 422)
    if s['load_factor'] is not None and (type(s['load_factor']) is not int or not 1 <= s['load_factor'] <= 10000):
        raise Fault('INVALID_IMPORT_LOAD_FACTOR', 422)
    if type(s['auto_pause_on_expired']) is not bool or type(s['validity_minutes']) is not int or not 0 <= s['validity_minutes'] <= 525600:
        raise Fault('INVALID_IMPORT_EXPIRY', 422)
    for k in ('model_mapping','compact_model_mapping'):
        if not isinstance(s[k], dict) or len(s[k]) > 100 or any(not isinstance(a,str) or not isinstance(b,str) or not 1 <= len(a) <= 200 or not 1 <= len(b) <= 200 for a,b in s[k].items()):
            raise Fault('INVALID_IMPORT_' + k.upper(), 422)
    if s['allow_app_server']=='enabled' and s['codex_cli_only']=='disabled':
        raise Fault('IMPORT_APP_SERVER_REQUIRES_CLI_ONLY', 422)
    return s


def import_extra(base, settings):
    extra = dict(base or {})
    written = {}
    if settings['ws_mode'] != 'inherit':
        for k in ('responses_websockets_v2_enabled','openai_ws_enabled'):
            extra.pop(k, None)
        written['openai_oauth_responses_websockets_v2_mode'] = settings['ws_mode']
        written['openai_oauth_responses_websockets_v2_enabled'] = settings['ws_mode'] != 'off'
    if settings['fingerprint_mode'] != 'inherit':
        written['codex_fingerprint_mode'] = settings['fingerprint_mode']
    for name, key in IMPORT_BOOL_KEYS.items():
        if settings[name] != 'inherit':
            written[key] = settings[name]=='enabled'
        if name=='passthrough' and settings[name] != 'inherit':
            extra.pop('openai_oauth_passthrough',None)
    if settings['compact_mode'] != 'inherit':
        written['openai_compact_mode'] = settings['compact_mode']
    extra.update(written)
    return extra, written


def validate(raw):
    if not isinstance(raw, dict) or set(raw) - set(DEFAULTS):
        raise Fault('INVALID_RULE_FIELDS', 422)
    r = {**DEFAULTS, **raw}
    r['account_settings'] = validate_import(r['account_settings'])
    if type(r['allow_empty_pool_purchase']) is not bool:
        raise Fault('INVALID_EMPTY_POOL_POLICY', 422)
    bounds = dict(unit_price_cents=(1, 10**9), group_id=(1, 2**31-1),
        target_percent=(1, 100), new_capacity=(1, 10000), five_threshold=(-1, 100),
        seven_threshold=(-1, 100), remaining_minutes=(0, 525600),
        min_accounts=(0, 10000), max_accounts=(0, 2**31-1), batch_limit=(1, 20),
        daily_budget_cents=(1, 10**10), cooldown_seconds=(1, 86400),
        sustain_seconds=(0, 86400), check_seconds=(10, 3600),
        interval_minutes=(1, 43200), hours_start=(0, 1439), hours_end=(0, 1439),
        priority=(0, 10000))
    for k, (lo, hi) in bounds.items():
        if type(r[k]) is not int or not lo <= r[k] <= hi:
            raise Fault('INVALID_' + k.upper(), 422)
    if r['mode'] not in ('concurrency', 'fixed', 'interval'):
        raise Fault('INVALID_MODE', 422)
    if r['ip_strategy'] not in ('random', 'least_used', 'fixed'):
        raise Fault('INVALID_IP_STRATEGY', 422)
    for k in ('destination_groups', 'proxy_pool'):
        if not isinstance(r[k], list) or len(r[k]) > 20000 or any(type(i) is not int or i <= 0 for i in r[k]) or len(set(r[k])) != len(r[k]):
            raise Fault('INVALID_' + k.upper(), 422)
    if r['group_id'] not in r['destination_groups']:
        raise Fault('MONITOR_GROUP_REQUIRED', 422)
    if r['max_accounts'] and r['max_accounts'] < r['min_accounts']:
        raise Fault('ACCOUNT_LIMIT_BELOW_MINIMUM', 422)
    if r['ip_strategy'] == 'fixed' and (type(r['proxy_id']) is not int or r['proxy_id'] <= 0):
        raise Fault('FIXED_IP_REQUIRED', 422)
    if not number(r['rate_multiplier']) or not 0 <= r['rate_multiplier'] <= 100:
        raise Fault('INVALID_RATE_MULTIPLIER', 422)
    if not isinstance(r['models'], list) or len(r['models']) > 100 or any(not isinstance(m, str) or len(m) > 200 for m in r['models']):
        raise Fault('INVALID_MODELS', 422)
    if not isinstance(r['name'], str) or not 1 <= len(r['name']) <= 100 or not isinstance(r['product_id'], str) or not 1 <= len(r['product_id']) <= 128:
        raise Fault('PRODUCT_AND_NAME_REQUIRED', 422)
    return r


def in_hours(r, now):
    minute = dt.datetime.fromtimestamp(now, CST).hour * 60 + dt.datetime.fromtimestamp(now, CST).minute
    a, b = r['hours_start'], r['hours_end']
    return a == b or (a <= minute < b if a < b else minute >= a or minute < b)


def healthy(a, now):
    if a.get('status') != 'active' or a.get('schedulable') is not True:
        return False
    for k in ('rate_limit_reset_at', 'overload_until', 'temp_unschedulable_until', 'rate_limit_monitor_until'):
        t = stamp(a.get(k))
        if t and t > now:
            return False
    expiry = stamp(a.get('expires_at'))
    return not expiry or expiry > now


def quota_remaining(u, window, now):
    if not isinstance(u, dict) or u.get('error') or u.get('error_code'):
        raise Fault('QUOTA_UNKNOWN')
    updated = stamp(u.get('updated_at'))
    w = u.get(window)
    if not updated or not -30 <= now - updated <= 660 or not isinstance(w, dict) or not number(w.get('utilization')) or not 0 <= w['utilization'] <= 100:
        raise Fault('QUOTA_STALE_OR_MISSING')
    reset = stamp(w.get('resets_at'))
    if not reset or (reset <= now and not (w['utilization'] == 0 and abs(reset-updated) <= 30)):
        raise Fault('QUOTA_RESET_UNKNOWN')
    return 100 - w['utilization']


def observation(r, accounts, usage, now):
    used, capacity, count, expiry_unknown, base_count, base_capacity = 0, 0, 0, 0, 0, 0
    rows = []
    for a in accounts:
        if not number(a.get('current_concurrency')) or a['current_concurrency'] < 0:
            raise Fault('CONCURRENCY_UNKNOWN')
        used += a['current_concurrency']
        row = {k: a.get(k) for k in ('id', 'name', 'status', 'proxy_id', 'concurrency', 'current_concurrency', 'expires_at')}
        row.update(five_remaining=None, seven_remaining=None, usable=False, exclusions=[], remaining_minutes=None)
        expiry = stamp(a.get('expires_at'))
        if expiry:
            row['remaining_minutes'] = round((expiry-now)/60, 2)
        if healthy(a, now):
            if not number(a.get('concurrency')) or a['concurrency'] <= 0:
                raise Fault('CAPACITY_UNKNOWN')
            usable = True
            base_count += 1
            base_capacity += a['concurrency']
            for field, window, output in [('five_threshold', 'five_hour', 'five_remaining'), ('seven_threshold', 'seven_day', 'seven_remaining')]:
                if r['mode'] != 'interval' and r[field] >= 0:
                    remaining = quota_remaining(usage.get(a['id']), window, now)
                    row[output] = remaining
                    if remaining <= r[field]:
                        row['exclusions'].append('five_quota' if field=='five_threshold' else 'seven_quota')
                    usable = usable and remaining > r[field]
            expiry = stamp(a.get('expires_at'))
            if r['mode'] != 'interval' and r['remaining_minutes']:
                if expiry:
                    usable = usable and expiry - now > r['remaining_minutes'] * 60
                    if expiry - now <= r['remaining_minutes'] * 60:
                        row['exclusions'].append('expiry')
                else:
                    expiry_unknown += 1
            if usable:
                count += 1
                capacity += a['concurrency']
            row['usable'] = usable
        else:
            row['exclusions'].append('expired' if expiry and expiry <= now else 'unavailable')
        rows.append(row)
    target = used / (r['target_percent'] / 100)
    quantity = max(0, r['min_accounts']-count)
    if r['mode'] == 'concurrency':
        quantity = max(quantity, math.ceil(max(0, target-capacity) / r['new_capacity']))
    if r['mode'] == 'interval':
        quantity = r['batch_limit']
    reasons = []
    if r['mode'] == 'interval':
        reasons.append(dict(code='interval', interval_minutes=r['interval_minutes'], batch_limit=r['batch_limit']))
    else:
        if r['mode']=='concurrency' and target > capacity:
            reasons.append(dict(code='concurrency' if target>base_capacity else 'replacement_capacity', used=used, usable_capacity=capacity,
                base_capacity=base_capacity, target_percent=r['target_percent'], target_capacity=math.ceil(target),
                gap_capacity=round(target-capacity,2)))
        if count < r['min_accounts']:
            reasons.append(dict(code='min_accounts', usable_accounts=count, min_accounts=r['min_accounts'], gap_accounts=r['min_accounts']-count))
        for code,threshold in [('expiry',r['remaining_minutes']),('five_quota',r['five_threshold']),('seven_quota',r['seven_threshold'])]:
            affected=[a for a in rows if code in a['exclusions']]
            if quantity and affected:
                reasons.append(dict(code=code, threshold=threshold, affected_accounts=len(affected),
                    accounts=[{k:a.get(k) for k in ('id','name','remaining_minutes','five_remaining','seven_remaining')} for a in affected[:20]]))
    suggested_quantity = quantity
    if r['max_accounts']:
        quantity = min(quantity, max(0, r['max_accounts']-count))
    quantity = min(quantity, r['batch_limit'])
    reason = 'shortage' if quantity else ('account_limit' if suggested_quantity else 'sufficient')
    if quantity and base_count == 0 and not r.get('allow_empty_pool_purchase', True):
        quantity,reason = 0,'empty_pool_manual'
    return dict(at=now, used=used, capacity=capacity, usable_accounts=count,
        base_accounts=base_count, base_capacity=base_capacity,
        total_accounts=len(accounts), target_capacity=math.ceil(target),
        utilization=round(used/capacity*100, 1) if capacity else None,
        quantity=quantity, expiry_unknown_accounts=expiry_unknown, accounts=rows,
        suggested_quantity=suggested_quantity, reasons=reasons, reason=reason)


def delivery_lease(detail, status, now=None):
    """The market's supply.started_at is immutable actual delivery, not receipt/import/login time."""
    candidates=[]
    for obj in (detail,status):
        timing=obj.get('timing') or {}
        supply=timing.get('supply') or {}
        value=stamp(supply.get('started_at')) if isinstance(supply,dict) else None
        if value:
            candidates.append(value)
    if not candidates:
        raise Fault('DELIVERY_TIME_UNKNOWN')
    delivered=min(candidates)
    if delivered <= 0 or delivered > (now or time.time())+30:
        raise Fault('DELIVERY_TIME_INVALID')
    return delivered, delivered+ACCOUNT_LEASE_SECONDS


def choose_proxy(r, proxies, now, reservations=None):
    pool = [p for p in proxies if p.get('status') == 'active' and
        (not stamp(p.get('expires_at')) or stamp(p['expires_at']) > now) and
        (not r['proxy_pool'] or p['id'] in r['proxy_pool'])]
    if r['ip_strategy'] == 'fixed':
        pool = [p for p in pool if p['id'] == r['proxy_id']]
    if not pool:
        raise Fault('NO_ELIGIBLE_IP')
    if r['ip_strategy'] == 'random':
        return secrets.choice(pool)['id']
    if r['ip_strategy'] == 'fixed':
        return pool[0]['id']
    if any(type(p.get('account_count')) is not int or p['account_count'] < 0 for p in pool):
        raise Fault('IP_LOAD_UNKNOWN')
    load = reservations or {}
    # Least occupied means total bound accounts, including this batch's reservations.
    minimum = min(p['account_count'] + load.get(p['id'], 0) for p in pool)
    return secrets.choice([p for p in pool if p['account_count'] + load.get(p['id'], 0) == minimum])['id']


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise Fault('UPSTREAM_REDIRECT_REJECTED', 502)


class Client:
    def __init__(self, config):
        self.c = config
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        self.market_lock = threading.Lock()
        self.last_market = 0

    def call(self, target, path, method='GET', body=None, idem=None, bearer=None, identity_headers=None):
        market = target == 'market'
        base = self.c['market_url'] + '/api/customer/v1' if market else self.c['sub2_url'] + '/api/v1'
        headers = {'User-Agent': 'Mozilla/5.0 AutoSupply/1.0', 'Accept': 'application/json', 'Content-Type': 'application/json'}
        if market:
            headers['Authorization'] = 'Bearer ' + self.c['market_key']
        elif bearer:
            headers['Authorization'] = bearer
            if path == '/auth/me' and identity_headers:
                headers.update(identity_headers)
        else:
            headers['x-api-key'] = self.c['admin_key']
        if idem:
            headers['Idempotency-Key'] = idem
        data = json.dumps(body, separators=(',', ':')).encode() if body is not None else None
        req = urllib.request.Request(base + path, data=data, headers=headers, method=method)
        context = {'target':target,'method':method,'path':urllib.parse.urlsplit(path).path}
        # Leave headroom under the documented 60 requests/minute key limit.
        with self.market_lock if market else contextlib.nullcontext():
            if market:
                time.sleep(max(0, 1.1-(time.monotonic()-self.last_market)))
                self.last_market = time.monotonic()
            try:
                with self.opener.open(req, timeout=35) as resp:
                    raw = resp.read(8*1024*1024+1)
                if len(raw) > 8*1024*1024:
                    raise Fault('UPSTREAM_RESPONSE_TOO_LARGE', 502)
                result = json.loads(raw)
            except urllib.error.HTTPError as e:
                code = 'HTTP_' + str(e.code)
                try:
                    obj = json.loads(e.read(4096))
                    code = obj.get('error', {}).get('code') or obj.get('reason') or code
                except (ValueError, AttributeError):
                    pass
                raise Fault(str(code)[:100], e.code, {**context,'http_status':e.code},
                    retry_after_seconds(e.headers.get('Retry-After'))) from None
            except (OSError, ValueError, http.client.HTTPException):
                raise Fault('UPSTREAM_UNCERTAIN', 502, {**context,'http_status':None}) from None
        if not isinstance(result, (dict, list)):
            raise Fault('INVALID_UPSTREAM_RESPONSE', 502)
        return result.get('data') if not market and isinstance(result, dict) and 'data' in result else result

    def sub(self, path, method='GET', body=None):
        return self.call('sub', '/admin' + path, method, body)

    def market(self, path, method='GET', body=None, idem=None):
        return self.call('market', path, method, body, idem)

    def accounts(self, group=None, search=None):
        start, found, seen, total = time.time(), [], set(), None
        for page in range(1, 10001):
            q = dict(platform='openai', type='oauth', page=page, page_size=100,
                lite=1, include_scheduler_score=0, sort_by='id', sort_order='asc')
            if group is not None:
                q['group'] = group
            if search:
                q['search'] = search
            data = self.sub('/accounts?' + urllib.parse.urlencode(q))
            if not isinstance(data, dict) or type(data.get('total')) is not int or not isinstance(data.get('items'), list):
                raise Fault('ACCOUNT_PAGE_INVALID')
            if total is not None and total != data['total']:
                raise Fault('ACCOUNT_SNAPSHOT_CHANGED')
            total = data['total']
            for a in data['items']:
                if a.get('id') in seen or type(a.get('id')) is not int:
                    raise Fault('ACCOUNT_PAGE_DUPLICATE')
                seen.add(a['id'])
                found.append(a)
            if time.time()-start > 60:
                raise Fault('ACCOUNT_SNAPSHOT_STALE')
            if len(found) == total:
                return found
            if len(found) > total or not data['items']:
                raise Fault('ACCOUNT_PAGE_INCOMPLETE')
        raise Fault('ACCOUNT_PAGE_LIMIT')


class Engine:
    def __init__(self, db, client):
        self.client, self.lock = client, threading.RLock()
        self.db_path = str(db)
        self.db = sqlite3.connect(db, check_same_thread=False, isolation_level=None)
        self.db.row_factory = sqlite3.Row
        self.db.executescript('''PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
          CREATE TABLE IF NOT EXISTS rules(id TEXT PRIMARY KEY, config TEXT NOT NULL,
            enabled INTEGER DEFAULT 0, preview TEXT, preview_at REAL DEFAULT 0,
            shortage_at REAL DEFAULT 0, last_buy REAL DEFAULT 0, last_check REAL DEFAULT 0,
            error TEXT DEFAULT '', created REAL);
          CREATE TABLE IF NOT EXISTS batches(id TEXT PRIMARY KEY, rule_id TEXT, config TEXT,
            body TEXT, created REAL, day TEXT, cost INTEGER, state TEXT, response TEXT,
            error TEXT DEFAULT '');
          CREATE TABLE IF NOT EXISTS orders(id TEXT PRIMARY KEY, batch_id TEXT, state TEXT,
            proxy_id INTEGER, account_id INTEGER, error TEXT DEFAULT '', updated REAL,
            received_at REAL, expected TEXT);
          CREATE TABLE IF NOT EXISTS events(id INTEGER PRIMARY KEY, at REAL, rule_id TEXT,
            action TEXT, detail TEXT);
          CREATE TABLE IF NOT EXISTS saves(id TEXT PRIMARY KEY, digest TEXT, rule_id TEXT);
        ''')
        # Additive migration: original orders, amounts and idempotency bodies are never rewritten.
        for table,fields in {
            'rules':{'last_sample_at':'REAL DEFAULT 0','last_monitor_error':"TEXT DEFAULT ''",'checking':'INTEGER DEFAULT 0'},
            'batches':{'trigger_json':'TEXT'},
            'orders':{'delivered_at':'REAL','lease_expires_at':'REAL','effective_expires_at':'REAL'},
            'events':{'level':"TEXT DEFAULT 'info'",'data':"TEXT DEFAULT '{}'"},
        }.items():
            present={r[1] for r in self.db.execute('PRAGMA table_info('+table+')')}
            for name,sqltype in fields.items():
                if name not in present:self.db.execute('ALTER TABLE '+table+' ADD COLUMN '+name+' '+sqltype)
        for table in ('rules','batches'):
            present={r[1] for r in self.db.execute('PRAGMA table_info('+table+')')}
            for name,sqltype in {'retry_count':'INTEGER DEFAULT 0','retry_at':'REAL DEFAULT 0',
                    'retry_error':"TEXT DEFAULT ''",'retry_context':"TEXT DEFAULT '{}'"}.items():
                if name not in present:self.db.execute('ALTER TABLE '+table+' ADD COLUMN '+name+' '+sqltype)
        present={r[1] for r in self.db.execute('PRAGMA table_info(rules)')}
        for name,sqltype in {'merchant_wait_until':'REAL DEFAULT 0','merchant_wait_since':'REAL DEFAULT 0',
                'merchant_wait_count':'INTEGER DEFAULT 0','merchant_wait_context':"TEXT DEFAULT '{}'"}.items():
            if name not in present:self.db.execute('ALTER TABLE rules ADD COLUMN '+name+' '+sqltype)
        self.db.execute('UPDATE rules SET checking=0 WHERE checking!=0')

    def event(self, rid, action, detail='', data=None, level='info'):
        self.db.execute('INSERT INTO events(at,rule_id,action,detail,level,data) VALUES(?,?,?,?,?,?)',
            (time.time(), rid, action, detail[:300],level,json.dumps(data or {},ensure_ascii=False)))

    def defer_retry(self, table, identity, error):
        assert table in ('rules','batches') and transient_fault(error)
        row=self.db.execute('SELECT * FROM '+table+' WHERE id=?',(identity,)).fetchone()
        count=row['retry_count']+1
        delay=max(min(RETRY_MAX_SECONDS,RETRY_BASE_SECONDS*2**min(count-1,4)),error.retry_after)
        retry_at=time.time()+delay
        context={k:v for k,v in error.context.items() if k in ('target','method','path','http_status')}
        self.db.execute('UPDATE '+table+' SET retry_count=?,retry_at=?,retry_error=?,retry_context=? WHERE id=?',
            (count,retry_at,error.code,json.dumps(context),identity))
        rid=identity if table=='rules' else row['rule_id']
        if table=='rules':
            self.db.execute("UPDATE rules SET shortage_at=0,error='' WHERE id=?",(rid,))
        data={'scope':'rule' if table=='rules' else 'batch','retry_count':count,'retry_at':retry_at,
            'delay_seconds':delay,'error':error.code,**context}
        if table=='batches':data['batch_id']=identity
        self.event(rid,'retry_scheduled',error.code,data,level='warn')

    def retry_attempt(self, table, row):
        if not row['retry_count']:
            return
        data={'scope':'rule' if table=='rules' else 'batch','retry_count':row['retry_count'],
            'retry_at':row['retry_at'],'error':row['retry_error'],**json.loads(row['retry_context'] or '{}')}
        if table=='batches':data['batch_id']=row['id']
        self.event(row['id'] if table=='rules' else row['rule_id'],'retry_attempt',row['retry_error'],data)

    def clear_retry(self, table, identity, resolution='recovered', notify=True):
        assert table in ('rules','batches')
        row=self.db.execute('SELECT * FROM '+table+' WHERE id=?',(identity,)).fetchone()
        if not row or not row['retry_count']:
            return
        self.db.execute("UPDATE "+table+" SET retry_count=0,retry_at=0,retry_error='',retry_context='{}' WHERE id=?",(identity,))
        if notify:
            data={'scope':'rule' if table=='rules' else 'batch','retry_count':row['retry_count'],
                'error':row['retry_error'],'resolution':resolution}
            if table=='batches':data['batch_id']=identity
            self.event(identity if table=='rules' else row['rule_id'],'retry_recovered',row['retry_error'],data)

    def retry_gate(self, rid, reason, seconds):
        row,_=self.rule(rid)
        if not row['retry_count']:
            return
        retry_at=time.time()+max(10,seconds)
        self.db.execute('UPDATE rules SET retry_at=? WHERE id=?',(retry_at,rid))
        self.event(rid,'retry_delayed',row['retry_error'],{'scope':'rule','retry_count':row['retry_count'],
            'retry_at':retry_at,'delay_seconds':max(10,seconds),'error':row['retry_error'],'gate_reason':reason},level='warn')

    def wait_for_merchant(self, rid, context=None, error=None, activate=False):
        row,r=self.rule(rid);now=time.time();count=row['merchant_wait_count']+1
        saved=json.loads(row['merchant_wait_context'] or '{}')
        allowed=('product_id','title','service_status','service_label','price_cents','expected_price_cents','reason','batch_id')
        saved.update({k:v for k,v in (context or {}).items() if k in allowed})
        saved.update(product_id=r['product_id'],expected_price_cents=r['unit_price_cents'],
            last_error=error.code if error else '',reason='merchant_status_check_failed' if error else (context or {}).get('reason','merchant_paused'))
        delay=max(MERCHANT_CHECK_SECONDS,error.retry_after if error else 0);until=now+delay
        self.clear_retry('rules',rid,notify=False)
        self.db.execute("UPDATE rules SET merchant_wait_until=?,merchant_wait_since=?,merchant_wait_count=?,merchant_wait_context=?,shortage_at=0,error=''"+
            (',enabled=1' if activate else '')+' WHERE id=?',
            (until,row['merchant_wait_since'] or now,count,json.dumps(saved,ensure_ascii=False),rid))
        self.event(rid,'merchant_wait','MERCHANT_PAUSED',{'wait_reason':saved['reason'],'check_count':count,
            'next_check_at':until,'check_interval_seconds':delay,**saved},level='warn')

    def clear_merchant_wait(self, rid, notify=False):
        row,_=self.rule(rid)
        if not row['merchant_wait_count']:return
        self.db.execute("UPDATE rules SET merchant_wait_until=0,merchant_wait_since=0,merchant_wait_count=0,merchant_wait_context='{}' WHERE id=?",(rid,))
        if notify:self.event(rid,'merchant_resumed','接单恢复且价格未变，接下来重新采样',{'check_count':row['merchant_wait_count'],
            'product_id':json.loads(row['config'])['product_id'],'fresh_sample_required':True})

    def resume_product_paused_rule(self, rid):
        """One-time explicit operator migration; startup never enables paused rules."""
        row,r=self.rule(rid)
        control=self.db.execute("SELECT action,detail FROM events WHERE rule_id=? AND action IN ('paused','saved_paused','enabled','paused_error','merchant_wait_activated') ORDER BY id DESC LIMIT 1",(rid,)).fetchone()
        if row['enabled'] or row['error']!='PRODUCT_NOT_ORDERABLE' or not control or tuple(control)!=('paused_error','PRODUCT_NOT_ORDERABLE'):
            return False
        context={'reason':'explicit_resume_wait'}
        try:self.check_product(r)
        except Fault as e:
            if e.code!='MERCHANT_PAUSED':raise
            context.update(e.context)
        self.wait_for_merchant(rid,context,activate=True)
        self.event(rid,'merchant_wait_activated','按用户要求从商品暂停转入复售等待',{'product_id':r['product_id'],'previous_enabled':0,'enabled':1})
        return True

    @staticmethod
    def metrics(o):
        return {k:v for k,v in o.items() if k!='accounts'}

    def save_observation(self,rid,o,action='monitor_sample'):
        self.db.execute("UPDATE rules SET preview=?,last_sample_at=?,last_monitor_error='' WHERE id=?",(json.dumps(o),o['at'],rid))
        self.event(rid,action,o['reason'],self.metrics(o))

    def monitor(self,rid):
        _,r=self.rule(rid)
        try:
            o=self.sample(r)
            self.save_observation(rid,o,'manual_monitor')
            return o
        except Fault as e:
            self.db.execute('UPDATE rules SET last_monitor_error=? WHERE id=?',(e.code,rid))
            self.event(rid,'monitor_error',e.code,level='error')
            raise

    def monitoring_settings(self,rid,body):
        if not isinstance(body,dict) or set(body)-{'check_seconds','allow_empty_pool_purchase','spending_accepted'}:
            raise Fault('INVALID_MONITORING_SETTINGS',422)
        row,r=self.rule(rid)
        updated=validate({**r,**{k:v for k,v in body.items() if k!='spending_accepted'}})
        if row['enabled'] and not r['allow_empty_pool_purchase'] and updated['allow_empty_pool_purchase'] and body.get('spending_accepted') is not True:
            raise Fault('EMPTY_POOL_SPENDING_CONFIRMATION_REQUIRED')
        self.db.execute('UPDATE rules SET config=?,last_check=0,preview_at=0,shortage_at=0 WHERE id=?',(json.dumps(updated,sort_keys=True),rid))
        self.event(rid,'monitoring_settings','监控与空池首购策略更新',{'before':{k:r[k] for k in ('check_seconds','allow_empty_pool_purchase')},'after':{k:updated[k] for k in ('check_seconds','allow_empty_pool_purchase')}})
        return updated

    def rules(self):
        return [dict(x) | {'config': config_defaults(json.loads(x['config'])), 'preview': json.loads(x['preview']) if x['preview'] else None,
            'retry_context':json.loads(x['retry_context'] or '{}'),
            'merchant_wait_context':json.loads(x['merchant_wait_context'] or '{}'),
            'spent_cents': self.spent(x['id'])} for x in self.db.execute('SELECT * FROM rules ORDER BY created DESC')]

    def spent(self, rid):
        day = dt.datetime.now(CST).date().isoformat()
        return self.db.execute("SELECT COALESCE(SUM(cost),0) FROM batches WHERE rule_id=? AND day=? AND state!='rejected'", (rid, day)).fetchone()[0]

    def pending(self, rid=None):
        # Any unresolved local batch holds the purchase gate. Paid imports continue while paused.
        return self.db.execute("SELECT COUNT(*) FROM batches WHERE state NOT IN ('done','rejected')").fetchone()[0]

    def rule(self, rid):
        row = self.db.execute('SELECT * FROM rules WHERE id=?', (rid,)).fetchone()
        if not row:
            raise Fault('RULE_NOT_FOUND', 404)
        return row, config_defaults(json.loads(row['config']))

    def save(self, raw, rid=None, key=None):
        r = validate(raw)
        encoded = json.dumps(r, sort_keys=True)
        digest = hashlib.sha256(encoded.encode()).hexdigest()
        if rid is None:
            if not isinstance(key, str) or not re.fullmatch(r'[A-Za-z0-9_-]{16,128}', key):
                raise Fault('IDEMPOTENCY_KEY_REQUIRED', 422)
            old = self.db.execute('SELECT * FROM saves WHERE id=?', (key,)).fetchone()
            if old:
                if old['digest'] != digest:
                    raise Fault('IDEMPOTENCY_KEY_REUSED')
                return old['rule_id']
        else:
            row, _ = self.rule(rid)
            if row['enabled'] or self.pending():
                raise Fault('PAUSE_AND_FINISH_DELIVERY_BEFORE_EDIT')
        for other in self.rules():
            if other['id'] != rid and set(other['config']['destination_groups']) & set(r['destination_groups']):
                raise Fault('RULE_GROUP_OVERLAP')
        if rid:
            self.db.execute("UPDATE rules SET config=?,preview=NULL,preview_at=0,shortage_at=0,error='' WHERE id=?", (encoded, rid))
        else:
            rid = secrets.token_hex(12)
            self.db.execute('BEGIN IMMEDIATE')
            try:
                self.db.execute('INSERT INTO rules(id,config,created) VALUES(?,?,?)', (rid, encoded, time.time()))
                self.db.execute('INSERT INTO saves VALUES(?,?,?)', (key, digest, rid))
                self.db.execute('COMMIT')
            except Exception:
                self.db.execute('ROLLBACK')
                raise
        self.event(rid, 'saved_paused')
        return rid

    def sample(self, r):
        accounts = self.client.accounts(r['group_id'])
        if any(set(a.get('group_ids', [])) - set(r['destination_groups']) for a in accounts):
            # Account sharing across groups is legitimate; conflicting local rules are not.
            for a in accounts:
                for other in self.rules():
                    if other['config']['group_id'] != r['group_id'] and set(a.get('group_ids', [])) & set(other['config']['destination_groups']):
                        raise Fault('SHARED_ACCOUNT_RULE_OVERLAP')
        now, usage = time.time(), {}
        if r['mode'] != 'interval' and (r['five_threshold'] >= 0 or r['seven_threshold'] >= 0):
            live = [a for a in accounts if healthy(a, now)]
            with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
                # Queue at most six calls; a failure never leaves an entire large group queued.
                for offset in range(0, len(live), 6):
                    if time.time()-now > 60:
                        raise Fault('MONITOR_SNAPSHOT_STALE')
                    for aid, data in pool.map(lambda a: (a['id'], self.client.sub('/accounts/%d/usage' % a['id'])), live[offset:offset+6]):
                        for field, window in [('five_threshold','five_hour'),('seven_threshold','seven_day')]:
                            if r[field] >= 0:
                                quota_remaining(data, window, time.time())
                        usage[aid] = data
        if time.time()-now > 60:
            raise Fault('MONITOR_SNAPSHOT_STALE')
        return observation(r, accounts, usage, time.time())

    def check_product(self, r):
        p = self.client.market('/products/' + urllib.parse.quote(r['product_id'], safe=''))
        p = p.get('item', p)
        if p.get('price_cents') != r['unit_price_cents']:
            raise Fault('PRICE_CHANGED_CONFIRM',409,{'product_id':r['product_id'],
                'price_cents':p.get('price_cents'),'expected_price_cents':r['unit_price_cents']})
        expires=stamp(p.get('expires_at'))
        if p.get('active') is False or (expires and expires<=time.time()):
            raise Fault('PRODUCT_NOT_ORDERABLE')
        if p.get('can_order') is not True:
            if p.get('can_order') is False and p.get('active') is True and p.get('service_status')=='paused' and (not expires or expires>time.time()):
                raise Fault('MERCHANT_PAUSED',409,{'product_id':r['product_id'],'title':p.get('title',''),
                    'service_status':'paused','service_label':p.get('service_label','暂停接单'),
                    'price_cents':p['price_cents'],'expected_price_cents':r['unit_price_cents']})
            raise Fault('PRODUCT_NOT_ORDERABLE')
        return p

    def check_environment(self, r):
        groups = self.client.sub('/groups/all')
        allowed = {g['id'] for g in groups if g.get('status') == 'active' and g.get('platform') == 'openai'}
        if not set(r['destination_groups']) <= allowed:
            raise Fault('GROUP_UNAVAILABLE')
        proxies = self.client.sub('/proxies/all?with_count=true')
        choose_proxy(r, proxies, time.time())
        external = self.client.market('/group-supply')
        if not isinstance(external.get('items'), list):
            raise Fault('MARKET_RULES_UNKNOWN')
        for plan in external.get('items', []):
            if plan.get('status') in ('active', 'enabled', 'running') or plan.get('enabled'):
                raise Fault('MARKET_HAS_ACTIVE_RULES')
        plans = self.client.market('/plans')
        if not isinstance(plans.get('items'), list):
            raise Fault('MARKET_PLANS_UNKNOWN')
        if any(p.get('status') in ('active', 'running', 'stopping', 'scheduled') for p in plans.get('items', [])):
            raise Fault('MARKET_HAS_ACTIVE_PLANS')
        orders = self.client.market('/orders')
        if not isinstance(orders.get('items'), list):
            raise Fault('MARKET_ORDERS_UNKNOWN')
        own = {o[0] for o in self.db.execute('SELECT id FROM orders')}
        for order in orders['items']:
            if order.get('id') not in own and order.get('status') not in ('completed', 'refunded', 'cancelled', 'canceled'):
                raise Fault('MARKET_HAS_PENDING_ORDERS')
        self.check_product(r)
        return proxies

    def preview(self, rid):
        _, r = self.rule(rid)
        merchant=None
        try:self.check_environment(r)
        except Fault as e:
            if e.code!='MERCHANT_PAUSED':raise
            merchant=e.context
        o = self.sample(r)
        o.update(spent_cents=self.spent(rid), pending_batches=self.pending(),
            within_hours=in_hours(r, time.time()), price_cents=r['unit_price_cents'])
        if self.pending():
            o.update(quantity=0, reason='waiting_delivery')
        elif self.spent(rid) + r['unit_price_cents'] > r['daily_budget_cents']:
            o.update(quantity=0, reason='daily_budget')
        elif not o['within_hours']:
            o.update(quantity=0, reason='outside_hours')
        if merchant:o.update(quantity=0,reason='merchant_wait',merchant_paused=merchant)
        self.db.execute("UPDATE rules SET preview=?,preview_at=?,last_sample_at=?,error='',last_monitor_error='' WHERE id=?", (json.dumps(o), time.time(), o['at'], rid))
        self.event(rid, 'preview', o['reason'],self.metrics(o))
        return o

    def enable(self, rid, accepted):
        row, _ = self.rule(rid)
        if accepted is not True or not 0 <= time.time()-row['preview_at'] <= 90:
            raise Fault('FRESH_PREVIEW_AND_SPENDING_CONFIRMATION_REQUIRED')
        self.db.execute("UPDATE rules SET enabled=1,shortage_at=0,last_check=0,error='' WHERE id=?", (rid,))
        self.clear_retry('rules',rid,notify=False)
        self.clear_merchant_wait(rid)
        preview=json.loads(row['preview'] or '{}')
        if preview.get('merchant_paused'):self.wait_for_merchant(rid,preview['merchant_paused'])
        self.event(rid, 'enabled')

    def pause(self, rid):
        self.rule(rid)
        self.db.execute('UPDATE rules SET enabled=0,shortage_at=0 WHERE id=?', (rid,))
        self.clear_retry('rules',rid,notify=False)
        self.clear_merchant_wait(rid)
        self.event(rid, 'paused', '已支付订单继续交付')

    def purchase(self, rid, r, quantity, observation=None):
        if self.pending():
            raise Fault('WAITING_DELIVERY')
        quantity = min(quantity, (r['daily_budget_cents']-self.spent(rid)) // r['unit_price_cents'])
        if quantity <= 0:
            raise Fault('DAILY_BUDGET_REACHED')
        wallet = self.client.market('/wallet')
        if not number(wallet.get('purchasing_power_cents')) or wallet['purchasing_power_cents'] < r['unit_price_cents']*quantity:
            raise Fault('INSUFFICIENT_BALANCE', 402)
        key, now = 'autosupply-' + secrets.token_hex(20), time.time()
        body = dict(product_id=r['product_id'], expected_price_cents=r['unit_price_cents'], quantity=quantity,
            delivery_choice='download', allow_reservation=False, buyer_note='自动补号面板 ' + rid)
        trigger = self.metrics(observation) if observation else {'reason':'not_recorded','reasons':[]}
        trigger.update(first_purchase=not bool(self.db.execute("SELECT 1 FROM batches WHERE rule_id=? AND state!='rejected' LIMIT 1",(rid,)).fetchone()),
            purchase_at=now,actual_quantity=quantity,unit_price_cents=r['unit_price_cents'],daily_budget_cents=r['daily_budget_cents'],
            spent_before_cents=self.spent(rid),check_seconds=r['check_seconds'],sustain_seconds=r['sustain_seconds'],cooldown_seconds=r['cooldown_seconds'],
            lease_policy='交付起120分钟',rule_name=r['name'])
        self.db.execute('BEGIN IMMEDIATE')
        try:
            self.db.execute('INSERT INTO batches(id,rule_id,config,body,created,day,cost,state,trigger_json) VALUES(?,?,?,?,?,?,?,?,?)',
                (key, rid, json.dumps(r), json.dumps(body), now, dt.datetime.fromtimestamp(now, CST).date().isoformat(), quantity*r['unit_price_cents'], 'requesting',json.dumps(trigger,ensure_ascii=False)))
            self.db.execute('UPDATE rules SET last_buy=?,shortage_at=0 WHERE id=?', (now, rid))
            self.db.execute('COMMIT')
        except Exception:
            self.db.execute('ROLLBACK')
            raise
        self.event(rid, 'purchase_reserved', key,trigger)
        try:
            self.submit_batch(self.db.execute('SELECT * FROM batches WHERE id=?', (key,)).fetchone())
        except Fault as e:
            self.db.execute('UPDATE batches SET error=? WHERE id=?',(e.code,key))
            if e.code=='PRODUCT_NOT_ORDERABLE' and e.status==409:
                # A structured rejection is definitive; a lost response remains requesting and keeps its key.
                raise Fault('MERCHANT_PAUSED',409,{'product_id':r['product_id'],'reason':'purchase_rejected_product_unavailable','batch_id':key}) from None
            if transient_fault(e):self.defer_retry('batches',key,e)
            raise

    def submit_batch(self, batch):
        try:
            result = self.client.market('/orders', 'POST', json.loads(batch['body']), batch['id'])
        except Fault as e:
            # Only a documented, definitive non-charge error frees the reservation.
            definite = e.status in (401, 402, 403, 410, 422) or (e.status == 409 and e.code in ('PRICE_CHANGED_CONFIRM', 'OUT_OF_STOCK', 'SUB2_PROFILE_REQUIRED', 'CPA_PROFILE_REQUIRED','PRODUCT_NOT_ORDERABLE'))
            state = 'rejected' if definite else 'requesting'
            self.db.execute('UPDATE batches SET state=?,error=? WHERE id=?', (state, e.code, batch['id']))
            raise
        body = json.loads(batch['body'])
        orders = result.get('orders')
        if not isinstance(orders, list) or len(orders) != body['quantity'] or len({o.get('id') for o in orders}) != len(orders) or result.get('total_cents') != batch['cost']:
            raise Fault('PURCHASE_RESPONSE_UNCERTAIN')
        self.db.execute('BEGIN IMMEDIATE')
        try:
            accepted = [stamp(o.get('created_at')) for o in orders]
            accepted = [t for t in accepted if t]
            day = dt.datetime.fromtimestamp(min(accepted) if accepted else time.time(), CST).date().isoformat()
            self.db.execute("UPDATE batches SET state='delivering',response=?,day=?,error='' WHERE id=?", (json.dumps(result), day, batch['id']))
            self.db.execute('UPDATE rules SET last_buy=? WHERE id=?', (time.time(), batch['rule_id']))
            for o in orders:
                self.db.execute('INSERT OR IGNORE INTO orders(id,batch_id,state,updated) VALUES(?,?,?,?)', (o['id'], batch['id'], 'waiting', time.time()))
            self.db.execute('COMMIT')
        except Exception:
            self.db.execute('ROLLBACK')
            raise
        self.event(batch['rule_id'], 'ordered', str(len(orders)),{'batch_id':batch['id'],'quantity':len(orders),'amount_cents':batch['cost']})

    def import_order(self, order, batch):
        r = config_defaults(json.loads(batch['config']))
        oid = order['id']
        name = '自动补号:' + oid
        if order['state'] in ('importing', 'import_unknown'):
            matches = [a for a in self.client.accounts(search=name) if a.get('name') == name]
            if len(matches) != 1:
                raise Fault('IMPORT_RESULT_UNCERTAIN_REVIEW_REQUIRED')
            self.db.execute("UPDATE orders SET account_id=?,state='verifying' WHERE id=?", (matches[0]['id'], oid))
            order = self.db.execute('SELECT * FROM orders WHERE id=?', (oid,)).fetchone()
        if order['state'] == 'verifying':
            a = self.client.sub('/accounts/' + str(order['account_id']))
            self.verify_import(a, order, r)
            self.db.execute("UPDATE orders SET state='done',error='',updated=? WHERE id=?", (time.time(), oid))
            self.event(batch['rule_id'], 'import_verified', oid,{'batch_id':batch['id'],'order_id':oid,'account_id':order['account_id'],'proxy_id':order['proxy_id'],
                'delivered_at':order['delivered_at'],'lease_expires_at':order['lease_expires_at']})
            return
        if order['state'] != 'waiting':
            raise Fault('ORDER_NEEDS_REVIEW')
        detail = self.client.market('/orders/' + urllib.parse.quote(oid, safe=''))
        detail = detail.get('item', detail)
        status = self.client.market('/orders/' + urllib.parse.quote(oid, safe='') + '/status')
        status = status.get('item', status)
        if detail.get('status') in ('refunded', 'cancelled', 'disputed', 'failed'):
            raise Fault('ORDER_DELIVERY_ATTENTION')
        if not (status.get('can_download_json') is True or status.get('account_status', {}).get('can_download_json') is True):
            return
        delivered,lease_until=delivery_lease(detail,status)
        if order['delivered_at']:
            delivered=min(delivered,order['delivered_at'])
        lease_until=min(lease_until,delivered+ACCOUNT_LEASE_SECONDS,order['lease_expires_at'] or float('inf'))
        self.db.execute('UPDATE orders SET delivered_at=?,lease_expires_at=? WHERE id=?',(delivered,lease_until,oid))
        order=self.db.execute('SELECT * FROM orders WHERE id=?',(oid,)).fetchone()
        proxies = self.client.sub('/proxies/all?with_count=true')
        reserved = {}
        for p in self.db.execute("SELECT proxy_id,COUNT(*) AS n FROM orders WHERE state!='done' AND proxy_id IS NOT NULL GROUP BY proxy_id"):
            reserved[p['proxy_id']] = p['n']
        proxy = order['proxy_id'] or choose_proxy(r, proxies, time.time(), reserved)
        # Revalidate even a previously reserved fixed proxy before importing.
        choose_proxy({**r, 'ip_strategy': 'fixed', 'proxy_id': proxy}, proxies, time.time())
        self.db.execute('UPDATE orders SET proxy_id=? WHERE id=?', (proxy, oid))
        if not order['received_at']:
            # Audit the first download attempt; this never sets or extends the delivery lease.
            self.db.execute('UPDATE orders SET received_at=? WHERE id=?', (time.time(), oid))
            order = self.db.execute('SELECT * FROM orders WHERE id=?', (oid,)).fetchone()
        payload = self.client.market('/orders/' + urllib.parse.quote(oid, safe='') + '/json?kind=sub2')
        if isinstance(payload, dict) and 'data' in payload and 'accounts' not in payload:
            payload = payload['data']
        accounts = payload.get('accounts') if isinstance(payload, dict) else None
        if not isinstance(accounts, list) or len(accounts) != 1:
            raise Fault('EXPECTED_SINGLE_SUB2_ACCOUNT')
        source = accounts[0]
        credentials = source.get('credentials')
        if source.get('platform') != 'openai' or source.get('type') != 'oauth' or not isinstance(credentials, dict) or not credentials.get('access_token'):
            raise Fault('INVALID_SUB2_ACCOUNT_JSON')
        # Never silently replace an existing identity with a freshly purchased order.
        identity = credentials.get('email') or source.get('extra', {}).get('email')
        if not identity:
            raise Fault('ACCOUNT_IDENTITY_MISSING')
        if self.client.accounts(search=identity):
            raise Fault('ACCOUNT_IDENTITY_ALREADY_EXISTS')
        expires = [stamp(source.get('expires_at')),order['lease_expires_at']]
        timing = status.get('timing') or detail.get('timing') or {}
        expires += [stamp(timing.get('expires_at')), stamp(detail.get('expires_at'))]
        valid = [x for x in expires if x]
        settings = r['account_settings']
        if settings['validity_minutes']:
            valid.append(order['delivered_at'] + settings['validity_minutes']*60)
        extra, written = import_extra(source.get('extra'), settings)
        body = dict(name=name, notes='商城订单 ' + oid, platform='openai', type='oauth',
            credentials=credentials, extra=extra, proxy_id=proxy,
            concurrency=r['new_capacity'], priority=r['priority'], rate_multiplier=r['rate_multiplier'],
            group_ids=r['destination_groups'], auto_pause_on_expired=settings['auto_pause_on_expired'])
        if settings['load_factor'] is not None:
            body['load_factor'] = settings['load_factor']
        mapping = settings['model_mapping'] or {m:m for m in r['models']}
        if mapping:
            body['credentials']['model_mapping'] = mapping
        if settings['compact_model_mapping']:
            body['credentials']['compact_model_mapping'] = settings['compact_model_mapping']
        if valid:
            body['expires_at'] = int(min(valid))
            if body['expires_at'] <= time.time():
                raise Fault('DELIVERED_ACCOUNT_EXPIRED')
        self.db.execute('UPDATE orders SET effective_expires_at=? WHERE id=?',(body.get('expires_at'),oid))
        # Persist before the non-idempotent Sub2 create. Ambiguity reconciles, never re-creates.
        expected = {k:body[k] for k in ('priority','rate_multiplier','expires_at','load_factor','auto_pause_on_expired') if k in body}
        expected['email'] = identity
        expected['model_mapping'] = mapping
        expected['compact_model_mapping'] = settings['compact_model_mapping']
        expected['extra'] = written
        self.db.execute("UPDATE orders SET state='importing',updated=?,expected=? WHERE id=?", (time.time(), json.dumps(expected), oid))
        try:
            a = self.client.sub('/accounts', 'POST', body)
            if type(a.get('id')) is not int:
                raise Fault('IMPORT_RESPONSE_INVALID')
        except Fault:
            self.db.execute("UPDATE orders SET state='import_unknown' WHERE id=?", (oid,))
            raise
        self.db.execute("UPDATE orders SET state='verifying',account_id=? WHERE id=?", (a['id'], oid))
        self.import_order(self.db.execute('SELECT * FROM orders WHERE id=?', (oid,)).fetchone(), batch)

    @staticmethod
    def verify_import(a, order, r):
        if a.get('id') != order['account_id'] or a.get('name') != '自动补号:' + order['id'] or a.get('proxy_id') != order['proxy_id'] or a.get('concurrency') != r['new_capacity'] or set(a.get('group_ids', [])) != set(r['destination_groups']):
            raise Fault('IMPORT_READBACK_MISMATCH')
        if not (a.get('credentials_status', {}).get('has_access_token') is True or a.get('credentials', {}).get('access_token')):
            raise Fault('IMPORT_TOKEN_UNVERIFIED')
        expected = json.loads(order['expected'] or '{}')
        for k in ('priority','rate_multiplier','load_factor','auto_pause_on_expired'):
            if k in expected and a.get(k) != expected[k]:
                raise Fault('IMPORT_READBACK_' + k.upper())
        if expected.get('expires_at') and stamp(a.get('expires_at')) != expected['expires_at']:
            raise Fault('IMPORT_READBACK_EXPIRY')
        email = a.get('credentials', {}).get('email') or a.get('extra', {}).get('email')
        if email and email.casefold() != expected.get('email', '').casefold():
            raise Fault('IMPORT_READBACK_IDENTITY')
        if expected.get('models') and a.get('credentials', {}).get('model_mapping') != {m:m for m in expected['models']}:
            raise Fault('IMPORT_READBACK_MODELS')
        if expected.get('model_mapping') and a.get('credentials',{}).get('model_mapping') != expected['model_mapping']:
            raise Fault('IMPORT_READBACK_MODEL_MAPPING')
        if expected.get('compact_model_mapping') and a.get('credentials',{}).get('compact_model_mapping') != expected['compact_model_mapping']:
            raise Fault('IMPORT_READBACK_COMPACT_MODEL_MAPPING')
        actual_extra = a.get('extra') or {}
        semantic_defaults = {'codex_fingerprint_mode':'off','openai_compact_mode':'auto'}
        for key,value in expected.get('extra',{}).items():
            default = False if type(value) is bool else semantic_defaults.get(key)
            if actual_extra.get(key, default) != value:
                raise Fault('IMPORT_READBACK_' + key.upper())

    def deliveries(self):
        for batch in self.db.execute("SELECT * FROM batches WHERE state NOT IN ('done','rejected') ORDER BY created").fetchall():
            if batch['retry_at']>time.time():
                continue
            self.retry_attempt('batches',batch)
            try:
                if batch['state'] == 'requesting':
                    self.submit_batch(batch)
                    batch = self.db.execute('SELECT * FROM batches WHERE id=?', (batch['id'],)).fetchone()
                for order in self.db.execute("SELECT * FROM orders WHERE batch_id=? AND state!='done'", (batch['id'],)).fetchall():
                    try:
                        self.import_order(order, batch)
                    except Fault as e:
                        self.db.execute('UPDATE orders SET error=?,updated=? WHERE id=?', (e.code, time.time(), order['id']))
                        raise
                if not self.db.execute("SELECT COUNT(*) FROM orders WHERE batch_id=? AND state!='done'", (batch['id'],)).fetchone()[0]:
                    self.db.execute("UPDATE batches SET state='done',error='' WHERE id=?", (batch['id'],))
                else:
                    self.db.execute("UPDATE batches SET error='' WHERE id=?",(batch['id'],))
                self.clear_retry('batches',batch['id'])
            except Fault as e:
                self.db.execute('UPDATE batches SET error=? WHERE id=?', (e.code, batch['id']))
                if e.code=='PRODUCT_NOT_ORDERABLE' and e.status==409:
                    self.clear_retry('batches',batch['id'],notify=False)
                    row,r=self.rule(batch['rule_id'])
                    self.event(batch['rule_id'],'purchase_rejected',e.code,{'batch_id':batch['id'],'definitive_non_charge':True})
                    if row['enabled']:self.wait_for_merchant(batch['rule_id'],{'reason':'purchase_rejected_product_unavailable','batch_id':batch['id']})
                    continue
                if transient_fault(e):
                    self.defer_retry('batches',batch['id'],e)
                    continue
                self.clear_retry('batches',batch['id'],notify=False)
                if batch['error']!=e.code:
                    self.event(batch['rule_id'],'delivery_error',e.code,{'batch_id':batch['id']},level='error')
                self.clear_retry('rules',batch['rule_id'],notify=False)
                self.clear_merchant_wait(batch['rule_id'])
                self.db.execute('UPDATE rules SET enabled=0,error=? WHERE id=?', (e.code, batch['rule_id']))

    def tick(self):
        with self.lock:
            self.deliveries()
            for row in self.db.execute('SELECT * FROM rules WHERE enabled=1').fetchall():
                r, now = config_defaults(json.loads(row['config'])), time.time()
                if row['merchant_wait_until']>now:
                    continue
                if row['retry_at']>now:
                    continue
                if not row['retry_count'] and not row['merchant_wait_count'] and now-row['last_check'] < r['check_seconds']:
                    continue
                self.retry_attempt('rules',row)
                self.db.execute('UPDATE rules SET last_check=?,checking=1 WHERE id=?', (now, row['id']))
                pending_before=self.pending()
                o=None
                phase='merchant' if row['merchant_wait_count'] else 'sample'
                try:
                    if row['merchant_wait_count']:
                        self.event(row['id'],'merchant_check','到期复查商家接单状态和价格',{'product_id':r['product_id'],
                            'check_count':row['merchant_wait_count'],'expected_price_cents':r['unit_price_cents']})
                        self.check_product(r)
                        self.clear_merchant_wait(row['id'],notify=True)
                    phase='sample'
                    o=self.sample(r)
                    if pending_before or not in_hours(r, now):
                        o.update(quantity=0,reason='waiting_delivery' if pending_before else 'outside_hours')
                        self.save_observation(row['id'],o)
                        self.db.execute('UPDATE rules SET shortage_at=0 WHERE id=?', (row['id'],))
                        self.clear_retry('rules',row['id'],resolution=o['reason'])
                        continue
                    if not o['quantity']:
                        self.save_observation(row['id'],o)
                        self.db.execute('UPDATE rules SET shortage_at=0 WHERE id=?', (row['id'],))
                        self.clear_retry('rules',row['id'],resolution='no_demand')
                        continue
                    if not row['shortage_at']:
                        self.db.execute('UPDATE rules SET shortage_at=? WHERE id=?', (now, row['id']))
                        if r['sustain_seconds']:
                            o.update(reason='observing',wait_seconds=r['sustain_seconds'])
                            self.save_observation(row['id'],o)
                            self.retry_gate(row['id'],'observing',r['sustain_seconds'])
                            continue
                    wait = max(r['cooldown_seconds'], r['interval_minutes']*60 if r['mode']=='interval' else 0)
                    if now-row['last_buy'] < wait or now-(row['shortage_at'] or now) < r['sustain_seconds']:
                        o.update(reason='cooldown' if now-row['last_buy']<wait else 'observing',
                            wait_seconds=max(0,math.ceil(max(wait-(now-row['last_buy']),r['sustain_seconds']-(now-(row['shortage_at'] or now))))))
                        self.save_observation(row['id'],o)
                        self.retry_gate(row['id'],o['reason'],o['wait_seconds'])
                        continue
                    phase='purchase_environment'
                    self.check_environment(r)
                    if time.time()-o['at']>60:raise Fault('MONITOR_SNAPSHOT_STALE')
                    self.save_observation(row['id'],o)
                    self.purchase(row['id'], r, o['quantity'],o)
                    self.clear_retry('rules',row['id'])
                except Fault as e:
                    if o is not None:
                        o.update(reason='merchant_wait' if e.code=='MERCHANT_PAUSED' else 'retry_wait' if transient_fault(e) else 'purchase_blocked',quantity=0,blocking_error=e.code)
                        self.save_observation(row['id'],o)
                    elif phase=='sample':
                        self.db.execute('UPDATE rules SET last_monitor_error=? WHERE id=?',(e.code,row['id']))
                    if e.code=='MERCHANT_PAUSED':
                        self.wait_for_merchant(row['id'],e.context)
                        continue
                    if phase=='merchant' and transient_fault(e):
                        self.wait_for_merchant(row['id'],error=e)
                        continue
                    if transient_fault(e):
                        batch=self.db.execute("SELECT * FROM batches WHERE rule_id=? AND state NOT IN ('done','rejected') LIMIT 1",(row['id'],)).fetchone()
                        if batch and batch['retry_count']:
                            # purchase() already persisted the original batch's retry once.
                            self.clear_retry('rules',row['id'],notify=False)
                            self.db.execute("UPDATE rules SET shortage_at=0,error='' WHERE id=?",(row['id'],))
                        else:
                            self.defer_retry('rules',row['id'],e)
                        continue
                    if pending_before:
                        self.event(row['id'],'monitor_error',e.code,{'waiting_delivery':True},level='error')
                        continue
                    # Unknown readings reset sustained shortage; require an explicit re-enable.
                    self.clear_retry('rules',row['id'],notify=False)
                    self.clear_merchant_wait(row['id'])
                    self.db.execute('UPDATE rules SET enabled=0,shortage_at=0,error=? WHERE id=?', (e.code, row['id']))
                    self.event(row['id'], 'paused_error', e.code,{**(self.metrics(o) if o else {}),'phase':phase,**e.context},level='error')
                finally:
                    self.db.execute('UPDATE rules SET checking=0 WHERE id=?',(row['id'],))

    def records(self,kind,params):
        def arg(k,default=''):
            values=params.get(k,[default])
            return values[0] if isinstance(values,list) else values
        try:page,size=int(arg('page','1')),int(arg('page_size','10'))
        except (TypeError,ValueError):raise Fault('INVALID_PAGE',422)
        if not 1<=page<=1000000 or not 1<=size<=100:raise Fault('INVALID_PAGE',422)
        where,values=[],[]
        alias='e' if kind=='logs' else 'b'
        for query,column in [('rule_id','rule_id'),('action','action') if kind=='logs' else ('state','state')]:
            value=arg(query)
            if value:
                if not isinstance(value,str) or len(value)>100:raise Fault('INVALID_FILTER',422)
                where.append(alias+'.'+column+'=?');values.append(value)
        if arg('q'):
            q=arg('q')
            if len(q)>100:raise Fault('INVALID_FILTER',422)
            where.append('(e.detail LIKE ? OR e.action LIKE ? OR e.data LIKE ?)' if kind=='logs' else '(b.id LIKE ? OR b.body LIKE ? OR EXISTS (SELECT 1 FROM orders o WHERE o.batch_id=b.id AND o.id LIKE ?))')
            values.extend(['%'+q+'%']*3)
        for key,op,extra in [('from','>=',0),('to','<',1)]:
            if arg(key):
                try:date=dt.date.fromisoformat(arg(key))+dt.timedelta(days=extra)
                except ValueError:raise Fault('INVALID_DATE',422)
                where.append(alias+('.at' if kind=='logs' else '.created')+op+'?')
                values.append(dt.datetime.combine(date,dt.time(),CST).timestamp())
        level_expr="CASE WHEN e.action IN ('paused_error','delivery_error','monitor_error') THEN 'error' ELSE e.level END"
        if kind=='logs' and arg('level'):
            if arg('level') not in ('info','warn','error'):raise Fault('INVALID_LEVEL',422)
            where.append(level_expr+'=?');values.append(arg('level'))
        if kind=='purchases' and arg('reason'):
            if arg('reason')=='legacy':where.append('b.trigger_json IS NULL')
            else:
                where.append("EXISTS (SELECT 1 FROM json_each(COALESCE(b.trigger_json,'{}'),'$.reasons') WHERE json_extract(value,'$.code')=?)")
                values.append(arg('reason'))
        clause=' WHERE '+' AND '.join(where) if where else ''
        db=sqlite3.connect(Path(self.db_path).resolve().as_uri()+'?mode=ro',uri=True,timeout=5)
        db.row_factory=sqlite3.Row
        try:
            table='events e' if kind=='logs' else 'batches b'
            total=db.execute('SELECT COUNT(*) FROM '+table+clause,values).fetchone()[0]
            if kind=='logs':
                sql="SELECT e.*, "+level_expr+" AS display_level, json_extract(r.config,'$.name') AS rule_name FROM events e LEFT JOIN rules r ON r.id=e.rule_id"+clause+' ORDER BY e.id DESC LIMIT ? OFFSET ?'
            else:
                sql='SELECT b.* FROM batches b'+clause+' ORDER BY b.created DESC,b.id DESC LIMIT ? OFFSET ?'
            rows=db.execute(sql,[*values,size,(page-1)*size]).fetchall();items=[]
            for row in rows:
                row=dict(row)
                if kind=='logs':
                    row['data']=json.loads(row['data'] or '{}');items.append(row);continue
                config=config_defaults(json.loads(row['config']));body=json.loads(row['body'])
                orders=[{k:v for k,v in dict(o).items() if k!='expected'} for o in db.execute('SELECT * FROM orders WHERE batch_id=? ORDER BY id',(row['id'],))]
                trigger=json.loads(row['trigger_json']) if row['trigger_json'] else None
                items.append({k:row[k] for k in ('id','rule_id','created','day','cost','state','error','retry_count','retry_at','retry_error')}|
                    {'rule_name':config['name'],'quantity':body['quantity'],'unit_price_cents':body['expected_price_cents'],
                     'product_id':body['product_id'],'trigger':trigger,'config':config,'orders':orders,'retry_context':json.loads(row['retry_context'] or '{}')})
            return {'items':items,'total':total,'page':page,'page_size':size,'pages':math.ceil(total/size)}
        finally:db.close()

    def state(self):
        return dict(version=VERSION, rules=self.rules(),settings={'worker_tick_seconds':10,'browser_refresh_seconds':30,'lease_minutes':120,
                'retry_base_seconds':RETRY_BASE_SECONDS,'retry_max_seconds':RETRY_MAX_SECONDS,'merchant_check_seconds':MERCHANT_CHECK_SECONDS},
            batches=[{k:v for k,v in dict(x).items() if k not in ('body','config','response')} for x in self.db.execute('SELECT * FROM batches ORDER BY created DESC LIMIT 100')],
            orders=[{k:v for k,v in dict(x).items() if k != 'expected'} for x in self.db.execute('SELECT * FROM orders ORDER BY updated DESC LIMIT 200')],
            events=[dict(x) for x in self.db.execute('SELECT * FROM events ORDER BY id DESC LIMIT 100')])


class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True


def handler(engine, config):
    sessions, attempts, session_lock = {}, {}, threading.Lock()
    static = Path(__file__).parent / 'static'

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, fmt, *args):
            pass  # No auth headers, user input, or downloaded tokens in access logs.

        def reply(self, data, status=200, cookie=None):
            content = json.dumps(data, ensure_ascii=False).encode()
            self.send_response(status)
            self.send_header('Content-Type', 'application/json; charset=utf-8')
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Content-Length', str(len(content)))
            if cookie:
                self.send_header('Set-Cookie', cookie)
            self.end_headers()
            self.wfile.write(content)

        def session_id(self):
            cookie = http.cookies.SimpleCookie()
            try:
                cookie.load(self.headers.get('Cookie', ''))
            except http.cookies.CookieError:
                raise Fault('LOGIN_REQUIRED', 401)
            token = cookie.get('autosupply_sub2')
            return token.value if token else None

        def auth(self, require_bearer=False):
            sid = self.session_id()
            bearer = self.headers.get('Authorization', '')
            if not bearer and not require_bearer:
                with session_lock:
                    session = sessions.get(sid)
                    if session and session['expires'] > time.time():
                        bearer = session['bearer']
                    elif session:
                        sessions.pop(sid, None)
            if not bearer.startswith('Bearer ') or len(bearer) > 8192 or len(bearer) <= 7:
                raise Fault('LOGIN_REQUIRED', 401)
            try:
                # Nginx overwrites the forwarding headers; preserve the native IP/UA session binding.
                identity_headers = {'User-Agent':self.headers.get('User-Agent','')[:4096],
                    'X-Forwarded-For':self.headers.get('X-Forwarded-For',self.client_address[0])[:128],
                    'X-Real-IP':self.headers.get('X-Real-IP',self.client_address[0])[:128]}
                user = engine.client.call('sub', '/auth/me', bearer=bearer, identity_headers=identity_headers)
            except Fault as e:
                if sid:
                    with session_lock:
                        sessions.pop(sid, None)
                if e.status == 403:
                    raise Fault('ADMIN_REQUIRED', 403) from None
                if e.status == 401:
                    raise Fault('LOGIN_REQUIRED', 401) from None
                raise Fault('AUTH_SERVICE_UNAVAILABLE', 503) from None
            if user.get('status') != 'active':
                raise Fault('LOGIN_REQUIRED', 401)
            if user.get('role') != 'admin':
                if sid:
                    with session_lock:
                        sessions.pop(sid, None)
                raise Fault('ADMIN_REQUIRED', 403)
            return bearer, user

        def redirect_login(self):
            self.send_response(303)
            self.send_header('Location', LOGIN_URL)
            self.send_header('Cache-Control', 'no-store')
            self.send_header('Set-Cookie', 'autosupply_sub2=; Path=/auto-supply/; HttpOnly; Secure; SameSite=Strict; Max-Age=0')
            self.send_header('Content-Length', '0')
            self.end_headers()

        def forbidden(self):
            content = ('<!doctype html><html lang="zh-CN"><meta charset="utf-8">'
                '<meta name="viewport" content="width=device-width,initial-scale=1">'
                '<title>403 · 仅限管理员</title><h1>403 · 仅限 Sub2 管理员</h1>'
                '<p>当前账号没有工作台访问权限。</p><p><a href="/dashboard">返回用户中心</a>'
                ' · <a href="/login">前往 Sub2 登录</a></p></html>').encode()
            self.send_response(403)
            self.send_header('Content-Type', 'text/html; charset=utf-8')
            self.send_header('Cache-Control', 'no-store')
            self.send_header('Content-Security-Policy', "default-src 'none'; frame-ancestors 'none'")
            self.send_header('Content-Length', str(len(content)))
            self.end_headers()
            self.wfile.write(content)

        def do_GET(self):
            try:
                path = urllib.parse.urlsplit(self.path).path
                if path == '/health':
                    return self.reply({'status':'ok','version':VERSION})
                if path == '/forbidden':
                    return self.forbidden()
                if path == '/entry':
                    data=('<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">'
                        '<title>正在打开自动补号工作台</title><p id="entry-status">正在验证管理员登录状态…</p>'
                        '<script src="/auto-supply/menu-entry.js"></script></html>').encode()
                    self.send_response(200)
                    self.send_header('Content-Type','text/html; charset=utf-8')
                    self.send_header('Content-Security-Policy',"default-src 'self'; frame-ancestors 'self'; base-uri 'none'")
                    self.send_header('Referrer-Policy','no-referrer')
                    self.send_header('Cache-Control','no-store');self.send_header('Content-Length',str(len(data)))
                    self.end_headers();self.wfile.write(data);return
                if path in ('/login-bridge.js','/menu-entry.js'):
                    data = (static / path[1:]).read_bytes()
                    self.send_response(200)
                    self.send_header('Content-Type', 'text/javascript; charset=utf-8')
                    self.send_header('Cache-Control', 'no-store')
                    self.send_header('X-Content-Type-Options', 'nosniff')
                    self.send_header('Content-Length', str(len(data)))
                    self.end_headers()
                    self.wfile.write(data)
                    return
                self.auth()
                if path in ('/', '/index.html', '/logs','/purchases','/app.js', '/style.css'):
                    file = static / ('index.html' if path in ('/','/logs','/purchases') else path[1:])
                    data = file.read_bytes()
                    self.send_response(200)
                    self.send_header('Content-Type', {'.html':'text/html; charset=utf-8','.js':'text/javascript; charset=utf-8','.css':'text/css; charset=utf-8'}[file.suffix])
                    self.send_header('Content-Security-Policy', "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
                    self.send_header('Cache-Control', 'private, no-store')
                    self.send_header('X-Content-Type-Options', 'nosniff')
                    self.send_header('Content-Length', str(len(data)))
                    self.end_headers()
                    self.wfile.write(data)
                    return
                if path == '/api/session':
                    return self.reply({'role':'admin'})
                if path in ('/api/logs','/api/purchases'):
                    return self.reply(engine.records(path.split('/')[-1],urllib.parse.parse_qs(urllib.parse.urlsplit(self.path).query)))
                if path == '/api/state':
                    with engine.lock:
                        return self.reply(engine.state())
                if path == '/api/options':
                    groups = engine.client.sub('/groups/all')
                    proxies = engine.client.sub('/proxies/all?with_count=true')
                    return self.reply(dict(defaults=DEFAULTS,
                        groups=[{k:g.get(k) for k in ('id','name','platform','status')} for g in groups if g.get('platform')=='openai' and g.get('status')=='active'],
                        proxies=[{k:p.get(k) for k in ('id','name','status','expires_at','account_count','local_ipv6_address','host','port')} for p in proxies],
                        station='Sub2API · 管理面板'))
                if path == '/api/market':
                    return self.reply(dict(products=engine.client.market('/products?page_size=100'), wallet=engine.client.market('/wallet')))
                raise Fault('NOT_FOUND', 404)
            except Fault as e:
                if path in ('/', '/index.html','/logs','/purchases') and e.status == 401:
                    return self.redirect_login()
                if path in ('/', '/index.html','/logs','/purchases') and e.status == 403:
                    return self.forbidden()
                self.reply({'error':e.code}, e.status if 400 <= e.status <= 599 else 502)
            except Exception:
                self.reply({'error':'INTERNAL_ERROR'}, 500)

        def do_POST(self):
            try:
                if self.headers.get('X-Panel-Request') != '1':
                    raise Fault('REQUEST_HEADER_REQUIRED', 403)
                origin = self.headers.get('Origin')
                if origin and urllib.parse.urlsplit(origin).netloc != self.headers.get('Host'):
                    raise Fault('ORIGIN_REJECTED', 403)
                length = int(self.headers.get('Content-Length', 0))
                if not 0 < length <= 65536 or 'application/json' not in self.headers.get('Content-Type', ''):
                    raise Fault('INVALID_BODY', 422)
                body = json.loads(self.rfile.read(length))
                path = urllib.parse.urlsplit(self.path).path
                if path == '/api/login':
                    raise Fault('NOT_FOUND', 404)
                if path == '/api/session':
                    bearer, _ = self.auth(require_bearer=True)
                    ip = self.client_address[0]
                    with session_lock:
                        now = time.time()
                        recent = [t for t in attempts.get(ip, []) if now-t < 60]
                        attempts[ip] = recent + [now]
                        if len(recent) >= 20:
                            raise Fault('LOGIN_RATE_LIMITED', 429)
                        for token, session in list(sessions.items()):
                            if session['expires'] <= now:
                                del sessions[token]
                        old = self.session_id()
                        if old:
                            sessions.pop(old, None)
                        if len(sessions) >= 1024:
                            raise Fault('SESSION_LIMIT', 429)
                        token = secrets.token_urlsafe(32)
                        sessions[token] = {'bearer':bearer, 'expires':now+28800}
                    secure = '; Secure' if config.get('secure_cookie', True) else ''
                    return self.reply({'ok':True}, cookie='autosupply_sub2='+token+'; Path=/auto-supply/; HttpOnly; SameSite=Strict; Max-Age=28800'+secure)
                self.auth()
                if path == '/api/logout':
                    with session_lock:
                        sessions.pop(self.session_id(), None)
                    return self.reply({'ok':True}, cookie='autosupply_sub2=; Path=/auto-supply/; HttpOnly; SameSite=Strict; Secure; Max-Age=0')
                with engine.lock:
                    if path == '/api/rules':
                        return self.reply({'id':engine.save(body, key=self.headers.get('Idempotency-Key'))}, 201)
                    match = re.fullmatch(r'/api/rules/([a-f0-9]{24})/(edit|preview|monitor|monitoring|enable|pause|delete)', path)
                    if not match:
                        raise Fault('NOT_FOUND', 404)
                    rid, action = match.groups()
                    if action == 'edit':
                        engine.save(body, rid=rid)
                    elif action == 'preview':
                        return self.reply(engine.preview(rid))
                    elif action == 'monitor':
                        return self.reply(engine.monitor(rid))
                    elif action == 'monitoring':
                        return self.reply(engine.monitoring_settings(rid,body))
                    elif action == 'enable':
                        engine.enable(rid, body.get('spending_accepted'))
                    elif action == 'pause':
                        engine.pause(rid)
                    elif action == 'delete':
                        row, _ = engine.rule(rid)
                        if row['enabled'] or engine.pending():
                            raise Fault('PAUSE_AND_FINISH_DELIVERY_BEFORE_DELETE')
                        engine.db.execute('DELETE FROM rules WHERE id=?', (rid,))
                        engine.event(rid, 'deleted')
                    return self.reply({'ok':True})
            except Fault as e:
                self.reply({'error':e.code}, e.status if 400 <= e.status <= 599 else 502)
            except (ValueError, TypeError, AttributeError):
                self.reply({'error':'INVALID_BODY'}, 422)
            except Exception:
                self.reply({'error':'INTERNAL_ERROR'}, 500)

    return Handler


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--config', required=True)
    parser.add_argument('--db', required=True)
    parser.add_argument('--port', type=int, default=18767)
    args = parser.parse_args()
    config = json.loads(Path(args.config).read_text(encoding='utf-8-sig'))
    # Kernel lifetime lock prevents accidentally running two purchase workers on one DB.
    if os.name != 'nt':
        import fcntl
        lockfile = open(args.db + '.lock', 'a')
        fcntl.flock(lockfile, fcntl.LOCK_EX | fcntl.LOCK_NB)
    os.umask(0o077)
    engine = Engine(args.db, Client(config))
    def work():
        while True:
            try:
                engine.tick()
            except Exception as e:
                with engine.lock:
                    engine.db.execute('UPDATE rules SET enabled=0,shortage_at=0,error=?', ('WORKER_' + type(e).__name__,))
            time.sleep(10)
    threading.Thread(target=work, daemon=True).start()
    Server(('127.0.0.1', args.port), handler(engine, config)).serve_forever()


if __name__ == '__main__':
    main()
