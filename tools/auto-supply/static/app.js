'use strict';
const $ = s => document.querySelector(s);
const $$ = s => [...document.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const yuan = c => '¥' + (Number(c || 0)/100).toFixed(2);
const date = t => t ? new Date(t*1000).toLocaleString('zh-CN', {timeZone:'Asia/Shanghai',hour12:false}) : '—';
const ipNames = {random:'随机 IP',least_used:'最空闲 IP',fixed:'固定 IP'};
const modeNames = {concurrency:'并发 + 额度 / 时间',fixed:'固定数量',interval:'间隔采购'};
const messages = {LOGIN_REQUIRED:'请先连接管理员会话。',LOGIN_REJECTED:'密钥不匹配，请核对。',LOGIN_RATE_LIMITED:'登录尝试较多，请稍后再试。',INSUFFICIENT_BALANCE:'商城购买能力不足，请充值后重新预览并开启。',PRICE_CHANGED_CONFIRM:'商品价格已变更，请编辑规则重新确认。',QUOTA_STALE_OR_MISSING:'额度读数缺失或超过11分钟，本轮停止购买。可检查数据，或将不支持的额度阈值设为 -1。',QUOTA_RESET_UNKNOWN:'额度窗口重置数据未知，停止本轮。',QUOTA_UNKNOWN:'额度读取异常，停止本轮。',CONCURRENCY_UNKNOWN:'账号并发读数未知，停止本轮。',NO_ELIGIBLE_IP:'IP池内没有有效出口，请检查 IP管理。',FIXED_IP_REQUIRED:'请选择固定 IP。',RULE_GROUP_OVERLAP:'规则的推送分组与现有规则重叠，请编辑已有规则。',MARKET_HAS_ACTIVE_RULES:'商城已有运行中的补号规则，请先暂停，避免重复采购。',MARKET_HAS_ACTIVE_PLANS:'商城已有运行中的补货计划，请先暂停。',FRESH_PREVIEW_AND_SPENDING_CONFIRMATION_REQUIRED:'请在预览成功90秒内确认自动扣款。',IMPORT_RESULT_UNCERTAIN_REVIEW_REQUIRED:'导入结果待人工核对，面板保留原订单，不重新创建账号。',HTTP_403:'上游返回403，请检查密钥权限或商城连接。',DATABASE_BUSY:'商城数据库暂时繁忙。',UPSTREAM_UNCERTAIN:'上游请求超时或结果未知；采购重试会复用原幂等键。'};
const message = code => messages[code] || code;
let state = {rules:[],batches:[],orders:[],events:[]}, options, products=[], editId=null, enableId=null, refreshBusy=false;
let selectedPool=new Set(), fixedId='', saveKey='', marketLoaded=0;
const VIEW=location.pathname.replace(/\/$/,'').split('/').pop()==='logs'?'logs':location.pathname.replace(/\/$/,'').split('/').pop()==='purchases'?'purchases':'rules';
let recordsPage=1,recordsSeq=0,recordsData=null,monitoringId=null,stateLoaded=false;
const statusNames={requesting:'采购结果待确认',delivering:'交付中',done:'已核验到站',rejected:'未扣款 / 已拒绝',waiting:'等待交付',importing:'导入中',import_unknown:'导入结果待核对',verifying:'回读核验中'};
const decisionNames={sufficient:'容量充足',shortage:'存在补号缺口',daily_budget:'每日预算限制',waiting_delivery:'等待本批到站',outside_hours:'运行时段之外',empty_pool_manual:'空池首购关闭，等待人工导入',account_limit:'账号总量上限',observing:'缺口持续观察中',cooldown:'等待采购冷却/间隔',purchase_blocked:'采购条件阻断'};
const actionNames={saved_paused:'保存暂停规则',preview:'开启前预览',enabled:'开启自动采购',paused:'暂停新采购',paused_error:'异常暂停采购',purchase_reserved:'预留预算/采购请求',ordered:'商城已下单',import_verified:'账号导入核验通过',deleted:'删除规则',monitor_sample:'自动监控采样',manual_monitor:'手动只读刷新',monitor_error:'监控读取异常',monitoring_settings:'更新监控/首购设置',delivery_error:'交付/导入异常',lease_reconciled:'校准交付起两小时租期'};
const reasonNames={concurrency:'并发达到目标阈值',replacement_capacity:'替换后容量不足',min_accounts:'可继续使用账号不足',expiry:'账号临近到期',five_quota:'5小时额度不足',seven_quota:'7天额度不足',interval:'到达采购间隔'};
Object.assign(messages,{DELIVERY_TIME_UNKNOWN:'商城未提供实际交付时间，保留原订单等待处理；不以下载或导入时间重置租期。',DELIVERY_TIME_INVALID:'商城交付时间格式异常，已停止本轮。',DELIVERED_ACCOUNT_EXPIRED:'账号已超过交付起两小时有效期，保留原订单核对。',EMPTY_POOL_SPENDING_CONFIRMATION_REQUIRED:'请确认重新允许运行中的规则自动采购首号。',DAILY_BUDGET_REACHED:'当日采购已达到规则预算。',PAUSE_AND_FINISH_DELIVERY_BEFORE_EDIT:'请先暂停规则并等待已付款订单处理完成，再编辑完整规则；监控/首购设置可独立调整。'});
Object.assign(actionNames,{retry_scheduled:'临时故障 · 安排退避重试',retry_delayed:'重试等待 · 前置条件',retry_attempt:'开始重试',retry_recovered:'重试等待结束'});
Object.assign(decisionNames,{retry_wait:'临时错误，等待自动重试'});
function retryContext(value){let c=value||{};if(typeof c==='string'){try{c=JSON.parse(c);}catch{c={};}}return [c.target==='market'?'商城':c.target==='sub'?'Sub2':'',c.method,c.path,c.http_status?'HTTP '+c.http_status:''].filter(Boolean).join(' ');}
function retryBox(row,scope){if(!row.retry_count)return '';return `<div class="retry-wait" role="status"><strong>${scope==='batch'?'原采购批次重试':'规则自动重试'} · 连续失败 ${row.retry_count} 次</strong><div>原因：${esc(message(row.retry_error))} <span>${esc(retryContext(row.retry_context))}</span></div><div>下次第 ${row.retry_count} 次重试：${esc(date(row.retry_at))} <span data-retry-at="${row.retry_at}"></span></div><small>${scope==='batch'?'保持原批次、原参数与幂等键；不新增采购、不重复预留预算。':'规则保持启用；恢复后重新采样，不沿用过时缺口。'}</small></div>`;}
function retryEventHtml(e){const d=e.data||{};if(!['retry_scheduled','retry_delayed','retry_attempt','retry_recovered'].includes(e.action))return '';const resolution={no_demand:'当前无采购缺口',outside_hours:'已进入非采购时段',waiting_delivery:'继续等待原批次交付',observing:'重新观察缺口',cooldown:'重新等待冷却',recovered:'本轮处理恢复'};let text=e.action==='retry_delayed'?('连续失败 '+d.retry_count+' 次；'+(resolution[d.gate_reason]||d.gate_reason)+'；计划重试 '+date(d.retry_at)):e.action==='retry_scheduled'?`连续失败 ${d.retry_count} 次；下次第 ${d.retry_count} 次重试：${date(d.retry_at)}（退避 ${d.delay_seconds} 秒）`:e.action==='retry_attempt'?`正在执行第 ${d.retry_count} 次重试`:`重试等待结束，累计 ${d.retry_count} 次；${resolution[d.resolution]||d.resolution||'本轮处理恢复'}`;return `<div class="retry-event"><strong>${esc(text)}</strong><div>原因：${esc(message(d.error||e.detail))}</div><div>${esc(retryContext(d))}</div>${d.scope==='batch'?'<small>使用原采购批次与幂等键，预算不重复预留。</small>':''}</div>`;}
Object.assign(messages,{MERCHANT_PAUSED:'商家暂停接单，等待恢复。',PRODUCT_NOT_ORDERABLE:'商品未允许购买，请核对是否下架、到期或其他状态限制。'});
Object.assign(actionNames,{merchant_wait:'等待商家恢复接单',merchant_check:'定时复查接单状态与价格',merchant_resumed:'复售确认 · 重新采样',merchant_wait_activated:'转入复售等待',purchase_rejected:'商城明确拒单'});
Object.assign(decisionNames,{merchant_wait:'商家暂停接单，等待下次检查'});
function merchantReason(c){return c.reason==='merchant_status_check_failed'?'商家状态复查失败：'+message(c.last_error):c.reason==='purchase_rejected_product_unavailable'?'商城明确拒绝下单，等待核验接单状态':c.reason==='explicit_resume_wait'?'已按要求从旧暂停状态转入复售等待':'商家暂停接单';}
function merchantBox(r){if(!r.merchant_wait_count)return '';const c=r.merchant_wait_context||{};return `<div class="retry-wait merchant-wait" role="status"><strong>等待商家恢复接单 · 规则保持启用</strong><div>等待原因：${esc(merchantReason(c))}</div><div>下次检查：${esc(date(r.merchant_wait_until))} <span data-retry-at="${r.merchant_wait_until}"></span></div><small>每5分钟复查接单状态和规则确认价 ${yuan(c.expected_price_cents)}；恢复且价格未变后重新读取并发、判断缺口，不直接沿用旧采购建议。已检查 ${r.merchant_wait_count} 轮。</small></div>`;}
function merchantEventHtml(e){if(!['merchant_wait','merchant_check','merchant_resumed','merchant_wait_activated','purchase_rejected'].includes(e.action))return '';const d=e.data||{};let body=e.action==='merchant_wait'?`等待原因：${merchantReason(d)}；下次检查：${date(d.next_check_at)}；间隔 ${d.check_interval_seconds} 秒；已检查 ${d.check_count} 轮；规则确认价 ${yuan(d.expected_price_cents)}`:e.action==='merchant_resumed'?'商家已恢复接单且价格未变；接下来重新读取并发、判断当前缺口，不直接按旧建议购买。':e.action==='merchant_check'?'正在复查接单开关与价格；确认恢复后才读取新的并发数据。':e.action==='merchant_wait_activated'?'已按本次要求将旧商品暂停状态转为启用中的复售等待。':'商城明确拒单，原批次已记录，不盲目重复提交。';return `<div class="retry-event merchant-event">${esc(body)}</div>`;}
async function api(path, body, key) {
  const token = localStorage.getItem('auth_token');
  if (!token) {
    location.replace('/login?redirect=%2Fadmin%2Fdashboard&auto_supply=1');
    throw new Error('请先登录 Sub2 管理员账号。');
  }
  const headers = {'Content-Type':'application/json','X-Panel-Request':'1'};
  if (token) headers.Authorization = 'Bearer ' + token;
  if (key) headers['Idempotency-Key']=key;
  const response = await fetch('/auto-supply/api/'+path,{method:body===undefined?'GET':'POST',headers,credentials:'same-origin',body:body===undefined?undefined:JSON.stringify(body)});
  let data; try { data=await response.json(); } catch { throw new Error('服务响应异常，请稍后重试。'); }
  if (!response.ok) {
    if (data.error==='LOGIN_REQUIRED') {
      document.body.classList.add('auth-pending');
      location.replace('/login?redirect=%2Fadmin%2Fdashboard&auto_supply=1');
    }
    if (data.error==='ADMIN_REQUIRED') {
      document.body.classList.add('auth-pending');
      location.replace('./forbidden');
    }
    throw new Error(message(data.error || 'HTTP_'+response.status));
  }
  return data;
}
function notice(text, error=false) {$('#notice').textContent=text;$('#notice').className=error?'error':'';$('#notice').hidden=false;}
async function busy(button, task) { if(button.disabled) return; button.disabled=true;try{return await task();}catch(e){notice(e.message,true);}finally{button.disabled=false;} }
function render() {
  $('#rule-count').textContent=state.rules.length;
  $('#rules-badge').textContent=state.rules.length;
  $('#active-count').textContent=state.rules.filter(r=>r.enabled).length+' 条运行中 / '+state.rules.filter(r=>!r.enabled).length+' 条暂停';
  $('#spend').textContent=yuan(state.rules.reduce((n,r)=>n+r.spent_cents,0));
  $('#pending-count').textContent=state.batches.filter(b=>!['done','rejected'].includes(b.state)).length;
  const select=$('#record-filter [name=rule_id]'),selected=select.value||(!stateLoaded?(new URLSearchParams(location.search).get('rule_id')||''):'');stateLoaded=true;
  select.innerHTML='<option value="">全部规则</option>'+state.rules.map(r=>`<option value="${r.id}">${esc(r.config.name)}</option>`).join('');select.value=selected;
  $('#rule-list').innerHTML=state.rules.length?state.rules.map(r=>{
    const c=r.config,o=r.preview,last=r.last_sample_at||o?.at;const pendingRetries=state.batches.filter(b=>b.rule_id===r.id&&b.retry_count&&!['done','rejected'].includes(b.state)),waiting=r.retry_count||pendingRetries.length;
    return `<article class="rule"><div class="rule-head"><div><h3>${esc(c.name)} <span class="badge ${r.enabled?'running':''}">${r.enabled?(r.merchant_wait_count?'等待复售':waiting?'重试等待':'运行中'):'已暂停'}</span></h3><div class="rule-meta">${esc(modeNames[c.mode])} · 分组 ${c.group_id} · ${esc(ipNames[c.ip_strategy])} · 单价 ${yuan(c.unit_price_cents)}</div></div><div class="rule-actions"><button class="secondary" data-action="monitoring" data-id="${r.id}">监控/首购设置</button><button class="secondary" data-action="monitor" data-id="${r.id}">刷新监控</button><button class="secondary" data-action="preview" data-id="${r.id}">开启前预览</button><button class="${r.enabled?'secondary':'primary'}" data-action="${r.enabled?'pause':'enable'}" data-id="${r.id}">${r.enabled?'暂停采购':'开启自动购买'}</button><button class="secondary" data-action="edit" data-id="${r.id}" ${r.enabled?'disabled':''}>编辑完整规则</button><button class="secondary" data-action="delete" data-id="${r.id}" ${r.enabled?'disabled':''}>删除</button></div></div>
    ${r.error?'<div class="error">采购状态：'+esc(message(r.error))+'</div>':''}
    ${merchantBox(r)}${retryBox(r,'rule')}${pendingRetries.map(b=>retryBox(b,'batch')).join('')}
    ${r.last_monitor_error?'<div class="error">监控读取：'+esc(message(r.last_monitor_error))+'；保留上次成功数据，不以未知值采购。</div>':''}
    <div class="monitor-config"><div><small>Sub2并发读取周期</small><strong>${c.check_seconds} 秒</strong><span>${r.enabled?(r.checking?'正在读取':'运行中'):'规则暂停，不自动采样'}</span></div><div><small>上次检测尝试</small><strong>${esc(date(r.last_check))}</strong><span>上次成功：${esc(date(last))}</span></div><div><small>下一次计划检测</small><strong>${r.enabled?esc(date(r.merchant_wait_count?r.merchant_wait_until:r.retry_count?r.retry_at:(r.last_check||Date.now()/1000)+c.check_seconds)):'暂停'}</strong><span>后台10秒调度；网络耗时可延后</span></div></div>
    <p class="hint">临时错误自动退避：30 / 60 / 120 / 240 / 300 秒，之后最多每5分钟重试；上游指定更长等待时间时遵循 Retry-After。手动暂停仍停止新采购。</p>
    <p class="hint">商家暂停接单时保留规则，每5分钟复查；复售且价格未变后重新采样，仍检查预算、冷却与持续观察。</p>
    <p class="first-purchase"><strong>空池首购：${c.allow_empty_pool_purchase?'允许':'等待人工备号'}</strong> · 最少保留 ${c.min_accounts} 个 · 缺口持续 ${c.sustain_seconds} 秒 · 冷却 ${c.cooldown_seconds} 秒。${!c.allow_empty_pool_purchase?'基础可用账号为0时不自动采购。':c.mode==='interval'?'首次开启后也会按间隔模式购买首轮。':c.min_accounts>0?'无可用账号时会形成首购缺口，满足其余条件后自动购买。':'零并发且最低数量为0时，不会仅因池为空而购买。'}</p>
    <p class="hint">新号并发 ${c.new_capacity} · 优先级 ${c.priority} · WS ${esc(c.account_settings.ws_mode)} · 指纹 ${esc(c.account_settings.fingerprint_mode)} · 租期：商城交付起120分钟，提前${c.remaining_minutes}分钟补位</p>
    <div class="rule-metrics"><div><small>当前并发 / 可继续容量</small><strong>${o?o.used+' / '+o.capacity:'—'}</strong></div><div><small>基础可用 / 可继续使用账号</small><strong>${o?(o.base_accounts??'—')+' / '+o.usable_accounts:'—'}</strong></div><div><small>缺口建议 / 当前可采购</small><strong>${o?(o.suggested_quantity??o.quantity)+' / '+o.quantity:'—'}</strong></div><div><small>今日 / 每日预算</small><strong>${yuan(r.spent_cents)}</strong><small>/ ${yuan(c.daily_budget_cents)}</small></div><div><small>总量上限</small><strong>${c.max_accounts||'不限'}</strong></div></div>
    ${o?`<div class="monitor-time">成功采样 ${esc(date(last))} · ${last<Date.now()/1000-Math.max(60,c.check_seconds*2)?'上次数据（已陈旧）':'最近数据'} · ${esc(decisionNames[o.reason]||o.reason)}${o.wait_seconds?' · 预计等待 '+o.wait_seconds+' 秒':''}${o.blocking_error?' · '+esc(message(o.blocking_error)):''}</div><details><summary>查看分组账号与额度（${o.accounts.length}）</summary><div class="monitor-table"><table><thead><tr><th>账号</th><th>状态/替换原因</th><th>并发</th><th>5h / 7d剩余</th><th>IP</th><th>到期时间</th></tr></thead><tbody>${o.accounts.map(a=>`<tr><td title="${esc(a.name)}">${esc(a.name)}</td><td>${a.usable?'可继续使用':esc((a.exclusions||[]).map(x=>reasonNames[x]||({unavailable:'不可调度',expired:'已到期'})[x]||x).join('、')||a.status)}</td><td>${a.current_concurrency} / ${a.concurrency}</td><td>${a.five_remaining??'未知'} / ${a.seven_remaining??'未知'}</td><td>${a.proxy_id??'直连'}</td><td>${esc(a.expires_at?new Date(a.expires_at).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'未提供')}</td></tr>`).join('')}</tbody></table></div></details>`:''}</article>`;
  }).join(''):'<div class="empty"><h3>从第一条补号规则开始</h3><p>新建后暂停，预览并确认自动扣款后才会采购。</p><button class="secondary" id="empty-new">新建补号规则</button></div>';
  $('#empty-new')?.addEventListener('click',()=>openEditor());
}
async function refresh() { if(refreshBusy)return;refreshBusy=true;try{state=await api('state');render();}finally{refreshBusy=false;} }
async function loadOptions(force=false) { if(!options||force)options=await api('options'); }
async function loadMarket() {
  try {const m=await api('market');products=m.products.items||[];marketLoaded=Date.now();$('#wallet').textContent=yuan(m.wallet.purchasing_power_cents);$('#market-state').textContent=m.wallet.purchasing_power_cents?'自有余额 + 可用共享额度':'购买能力为0 · 充值后方可采购';}
  catch(e){$('#market-state').textContent='连接异常 · 未读取到新数据';notice(e.message,true);throw e;}
}
function proxyLabel(p) {return '#'+p.id+' '+p.name+' · 绑定 '+(p.account_count??'未知')+' 个账号';}
function renderProxies() {
  const q=$('#proxy-search').value.trim().toLowerCase(), now=Date.now();
  const eligible=options.proxies.filter(p=>p.status==='active'&&(!p.expires_at||new Date(p.expires_at).getTime()>now));
  const selected=eligible.filter(p=>selectedPool.has(p.id)||String(p.id)===String(fixedId));
  const filtered=eligible.filter(p=>!q||[p.id,p.name,p.host,p.local_ipv6_address].join(' ').toLowerCase().includes(q)).slice(0,100);
  const visible=[...new Map([...selected,...filtered].map(p=>[p.id,p])).values()];
  $('#rule-form [name=proxy_id]').innerHTML='<option value="">请选择有效 IP（'+eligible.length+' 个可用）</option>'+visible.map(p=>`<option value="${p.id}" ${String(p.id)===String(fixedId)?'selected':''}>${esc(proxyLabel(p))}</option>`).join('');
  $('#rule-form [name=proxy_pool]').innerHTML=visible.map(p=>`<option value="${p.id}" ${selectedPool.has(p.id)?'selected':''}>${esc(proxyLabel(p))}</option>`).join('');
}
function editorChange() {
  const f=$('#rule-form');$('#interval-field').hidden=f.elements.mode.value!=='interval';
  const fixed=f.elements.ip_strategy.value==='fixed';$('#fixed-field').hidden=!fixed;$('#pool-field').hidden=fixed;
  f.elements.target_percent.disabled=f.elements.mode.value!=='concurrency';
  for(const field of ['five_threshold','seven_threshold','remaining_minutes'])f.elements[field].disabled=f.elements.mode.value==='interval';
  const gid=Number(f.elements.group_id.value), check=$('#destination-groups input[value="'+gid+'"]');if(check)check.checked=true;
  const p=products.find(p=>p.id===f.elements.product_id.value);$('#product-hint').textContent=p?`本人单价 ${yuan(p.price_cents)} · 库存 ${p.stock??'未知'} · ${p.service_label||''} · 有效 ${p.validity_minutes||'未指定'} 分钟`:'请选择商品，保存时固定当前报价。';
}
async function openEditor(rule) {
  try {await loadOptions(true);if(!marketLoaded||Date.now()-marketLoaded>60000)await loadMarket();}catch(e){notice(e.message,true);return;}
  editId=rule?.id||null;saveKey=crypto.randomUUID().replaceAll('-','');
  const r=rule?.config||options.defaults, f=$('#rule-form');f.reset();
  $('#editor-title').textContent=rule?'编辑补号规则':'新建智能补号规则';$('#form-error').hidden=true;
  f.elements.product_id.innerHTML='<option value="">请选择商品</option>'+products.map(p=>`<option value="${esc(p.id)}">${esc(p.title)} · ${yuan(p.price_cents)}${p.can_order?'':' · 暂停接单'}</option>`).join('');
  f.elements.group_id.innerHTML=options.groups.map(g=>`<option value="${g.id}">${esc(g.name)} · 分组 ${g.id}</option>`).join('');
  $('#destination-groups').innerHTML=options.groups.map(g=>`<label><input type="checkbox" value="${g.id}" ${r.destination_groups.includes(g.id)?'checked':''}>${esc(g.name)} #${g.id}</label>`).join('');
  for(const [k,v] of Object.entries(r))if(f.elements[k]&&!['models','proxy_pool'].includes(k))f.elements[k].value=v??'';
  f.elements.daily_budget.value=(r.daily_budget_cents/100).toFixed(2);
  for(const [field,key] of [['start','hours_start'],['end','hours_end']])f.elements[field].value=String(Math.floor(r[key]/60)).padStart(2,'0')+':'+String(r[key]%60).padStart(2,'0');
  f.elements.models.value=r.models.join(', ');
  for(const [key,value] of Object.entries(r.account_settings||options.defaults.account_settings)){
    const field=f.elements['import_'+key];if(field)field.value=value&&typeof value==='object'?JSON.stringify(value,null,2):value??'';
  }
  selectedPool=new Set(r.proxy_pool);fixedId=r.proxy_id||'';$('#proxy-search').value='';renderProxies();editorChange();$('#editor').showModal();
}
$('#rule-form').addEventListener('change',editorChange);
$('#proxy-search').addEventListener('input',renderProxies);
$('#rule-form [name=proxy_id]').addEventListener('change',e=>fixedId=e.target.value);
$('#rule-form [name=proxy_pool]').addEventListener('change',e=>{for(const o of e.target.options){if(o.selected)selectedPool.add(Number(o.value));else selectedPool.delete(Number(o.value));}});
$('#rule-form').addEventListener('submit',async e=>{
  e.preventDefault();const f=e.target, button=f.querySelector('[type=submit]');button.disabled=true;$('#form-error').hidden=true;
  try {
    const r={...options.defaults};for(const k of Object.keys(r))if(f.elements[k]&&!['models','proxy_pool','proxy_id'].includes(k))r[k]=typeof r[k]==='number'?Number(f.elements[k].value):f.elements[k].value;
    const product=products.find(p=>p.id===r.product_id);if(!product)throw new Error('请选择有效商品。');r.unit_price_cents=product.price_cents;
    r.daily_budget_cents=Math.round(Number(f.elements.daily_budget.value)*100);r.allow_empty_pool_purchase=f.elements.allow_empty_pool_purchase.value==='true';
    for(const [field,key] of [['start','hours_start'],['end','hours_end']]){const [h,m]=f.elements[field].value.split(':').map(Number);r[key]=h*60+m;}
    r.destination_groups=$$('#destination-groups input:checked').map(el=>Number(el.value));r.proxy_pool=[...selectedPool];r.proxy_id=fixedId?Number(fixedId):null;r.models=f.elements.models.value.split(/[,，]/).map(s=>s.trim()).filter(Boolean);
    r.account_settings={...options.defaults.account_settings};
    for(const key of Object.keys(r.account_settings)){
      const value=f.elements['import_'+key].value;
      if(key.endsWith('model_mapping')){try{r.account_settings[key]=value.trim()?JSON.parse(value):{};}catch{throw new Error('模型映射必须是有效的 JSON 对象。');}}
      else if(key==='load_factor')r.account_settings[key]=value===''?null:Number(value);
      else if(key==='validity_minutes')r.account_settings[key]=Number(value);
      else if(key==='auto_pause_on_expired')r.account_settings[key]=value==='true';
      else r.account_settings[key]=value;
    }
    await api(editId?'rules/'+editId+'/edit':'rules',r,saveKey);$('#editor').close();notice('规则已保存并保持暂停。请先完成监控预览，再确认开启自动购买。');await refresh();
  }catch(err){$('#form-error').textContent=err.message;$('#form-error').hidden=false;}finally{button.disabled=false;}
});
$('#rule-list').addEventListener('click',async e=>{
  const button=e.target.closest('[data-action]');if(!button)return;const {id,action}=button.dataset;const r=state.rules.find(r=>r.id===id);
  if(action==='edit')return openEditor(r);
  if(action==='monitoring')return openMonitoring(r);
  await busy(button,async()=>{
    if(action==='enable'){
      if(!r.preview_at||Date.now()/1000-r.preview_at>90)throw new Error('请先点击「监控预览」，成功后90秒内开启。');
      enableId=id;$('#spending-accepted').checked=false;$('#enable-rule').disabled=true;$('#confirm-error').hidden=true;
      $('#confirm-description').textContent='即将开启「'+r.config.name+'」。';
      $('#confirm-summary').textContent='单价 '+yuan(r.config.unit_price_cents)+' / 个；单轮最多 '+r.config.batch_limit+' 个；每日上限 '+yuan(r.config.daily_budget_cents)+'；'+ipNames[r.config.ip_strategy]+'。';
      $('#confirm').showModal();return;
    }
    if(action==='delete'&&!window.confirm('删除这条暂停规则？已付款订单和审计记录仍会保留。'))return;
    if(action==='preview')notice('正在读取分组与有效额度，预览不会购买账号，请稍候。');
    await api('rules/'+id+'/'+action,{});await refresh();notice(action==='monitor'?'只读监控已刷新，未购买账号。':action==='preview'?'监控预览成功。预览不购买；90秒内可确认开启。':action==='pause'?'已暂停新采购，已付款订单仍继续交付。':'规则已删除。');
  });
});
$('#spending-accepted').addEventListener('change',e=>$('#enable-rule').disabled=!e.target.checked);
$('#enable-rule').addEventListener('click',async()=>{
  const b=$('#enable-rule');b.disabled=true;try{await api('rules/'+enableId+'/enable',{spending_accepted:$('#spending-accepted').checked});$('#confirm').close();await refresh();notice('自动购买已开启。面板将按规则持续监控。');}catch(e){$('#confirm-error').textContent=e.message;$('#confirm-error').hidden=false;}finally{b.disabled=!$('#spending-accepted').checked;}
});
$$('[data-close]').forEach(b=>b.addEventListener('click',()=>$('#'+b.dataset.close).close()));
$('#new-rule').addEventListener('click',e=>busy(e.currentTarget,()=>openEditor()));
$('#refresh').addEventListener('click',e=>busy(e.currentTarget,async()=>{await refresh();await loadMarket();notice('面板状态已刷新。采样时间以各条规则标注为准；需要重新采样请点击监控预览。');}));
function clock(){ $('#clock').textContent=new Date().toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false});$$('[data-expiry]').forEach(el=>{const n=Math.ceil((Number(el.dataset.expiry)-Date.now()/1000)/60);el.textContent=n>0?'剩余 '+n+' 分钟':'已到期';});$$('[data-retry-at]').forEach(el=>{const n=Math.ceil(Number(el.dataset.retryAt)-Date.now()/1000);el.textContent=n>0?'（约 '+n+' 秒后）':'（已到计划时间，等待后台执行）';});}clock();setInterval(clock,1000);
async function init(){try{await api('session');configurePage();document.body.classList.remove('auth-pending');await refresh();if(VIEW==='rules'){await loadOptions();await loadMarket();}else await loadRecords();}catch(e){notice(e.message,true);}}
setInterval(()=>{if(!document.hidden&&!$$('dialog[open]').length&&$('#auto-refresh').checked)(VIEW==='rules'?refresh():loadRecords()).catch(e=>notice(e.message,true));},30000);
document.addEventListener('visibilitychange',()=>{if(!document.hidden&&!$$('dialog[open]').length&&$('#auto-refresh').checked)(VIEW==='rules'?refresh():loadRecords()).catch(()=>{});});
function configurePage(){
  $$('[data-view]').forEach(a=>{a.classList.toggle('active',a.dataset.view===VIEW);if(a.dataset.view===VIEW)a.setAttribute('aria-current','page');});
  for(const id of ['rules','ip-guide'])$('#'+id).hidden=VIEW!=='rules';$('.stats').hidden=VIEW!=='rules';$('#new-rule').hidden=VIEW!=='rules';
  $('#records-page').hidden=VIEW==='rules';$('#purchase-list').hidden=VIEW!=='purchases';$('#log-list').hidden=VIEW!=='logs';
  $('#filter-level').hidden=VIEW!=='logs';$('#filter-state').hidden=VIEW!=='purchases';$('#filter-reason').hidden=VIEW!=='purchases';
  if(VIEW!=='rules'){
    $('#page-title').textContent=VIEW==='logs'?'运行日志':'购买记录';$('#records-title').textContent=VIEW==='logs'?'完整运行日志':'采购原因与账号交付';
    $('#page-description').textContent=VIEW==='logs'?'每次采样、条件判断、下单与异常，独立检索。':'每笔采购保留触发快照；每个账号从交付起计时两小时。';
    $('#record-note').textContent=VIEW==='logs'?'时间均为北京时间；旧日志未包含结构化数据的，仅展示原始记录。':'旧采购没有当时检测快照的标为「历史原因未记录」，不从现在的数据推断过去。';
  }
  const query=new URLSearchParams(location.search);for(const [k,v] of query)if($('#record-filter').elements[k])$('#record-filter').elements[k].value=v;
}
function reasonDetail(r){
  if(r.code==='concurrency'||r.code==='replacement_capacity')return `当前并发 ${r.used}；基础容量 ${r.base_capacity}；可继续容量 ${r.usable_capacity}；目标占用 ${r.target_percent}%；目标容量 ${r.target_capacity}；容量缺口 ${r.gap_capacity}`;
  if(r.code==='min_accounts')return `可继续使用 ${r.usable_accounts} 个，最低要求 ${r.min_accounts} 个，缺 ${r.gap_accounts} 个`;
  if(r.code==='expiry')return `${r.affected_accounts} 个账号剩余租期 ≤ ${r.threshold} 分钟；`+(r.accounts||[]).map(a=>`#${a.id}剩余${a.remaining_minutes}分钟`).join('，');
  if(r.code==='five_quota'||r.code==='seven_quota')return `${r.affected_accounts} 个账号剩余额度 ≤ ${r.threshold}%；`+(r.accounts||[]).map(a=>`#${a.id} ${r.code==='five_quota'?a.five_remaining:a.seven_remaining}%`).join('，');
  if(r.code==='interval')return `间隔 ${r.interval_minutes} 分钟，单轮最多 ${r.batch_limit} 个`;
  return '';
}
function triggerHtml(trigger){return trigger?.reasons?.length?trigger.reasons.map(r=>`<div class="cause"><strong>${esc(reasonNames[r.code]||r.code)}</strong><p>${esc(reasonDetail(r))}</p></div>`).join(''):'<div class="legacy-reason">历史原因未记录：当时未保存检测快照。</div>';}
function renderPurchases(data){
  const opened=new Set($$('#purchase-list details[open]').map(d=>d.dataset.batch));
  $('#purchase-list').innerHTML=data.items.length?data.items.map(b=>`<article class="purchase-card"><div class="purchase-header"><div><h3>${esc(b.rule_name)} <span class="badge ${b.state==='done'?'running':''}">${esc(statusNames[b.state]||b.state)}</span>${b.trigger?.first_purchase?'<span class="badge accent">首轮采购</span>':''}</h3><div class="hint">${date(b.created)} · ${esc(b.id)}</div></div><div class="purchase-amount">${yuan(b.cost)}<small>${b.quantity} 个 × ${yuan(b.unit_price_cents)}</small></div></div>
  <div class="causes">${triggerHtml(b.trigger)}</div>${retryBox(b,'batch')}${b.error&&!b.retry_count?'<div class="error">'+esc(message(b.error))+'</div>':''}
  ${b.trigger?`<p class="hint">检测快照 ${date(b.trigger.at)} · 原始建议 ${b.trigger.suggested_quantity??'未记录'} 个 / 实买 ${b.trigger.actual_quantity} 个 · 检测 ${b.trigger.check_seconds} 秒 · 持续 ${b.trigger.sustain_seconds} 秒 · 冷却 ${b.trigger.cooldown_seconds} 秒</p>`:`<p class="hint">历史规则快照：目标 ${b.config.target_percent}% / 最少 ${b.config.min_accounts} 个 / 临近到期 ${b.config.remaining_minutes} 分钟 / 监控 ${b.config.check_seconds} 秒。仅设置值，不代表当时实际读数。</p>`}
  <details data-batch="${esc(b.id)}" ${opened.has(b.id)?'open':''}><summary>订单、IP与交付租期（${b.orders.length}）</summary><div class="table-wrap"><table><thead><tr><th>订单 / 状态</th><th>Sub2账号 / 导入IP</th><th>实际交付时间</th><th>固定到期时间</th></tr></thead><tbody>${b.orders.map(o=>`<tr><td>${esc(o.id)}<small class="cell-sub">${esc(statusNames[o.state]||o.state)}${o.error?' · '+esc(message(o.error)):''}</small></td><td>${o.account_id?'#'+o.account_id:'待导入'} / ${o.proxy_id?'IP #'+o.proxy_id:'待分配'}</td><td>${date(o.delivered_at)}</td><td>${date(o.effective_expires_at||o.lease_expires_at)}${o.lease_expires_at?`<small class="cell-sub" data-expiry="${o.effective_expires_at||o.lease_expires_at}"></small>`:'<small class="cell-sub">待取得商城交付时间</small>'}</td></tr>`).join('')}</tbody></table></div></details><a class="history-link" href="/auto-supply/logs?q=${encodeURIComponent(b.id)}">查看本批日志 →</a></article>`).join(''):'<div class="empty">没有匹配的购买记录。</div>';clock();
}
function renderLogs(data){
  $('#log-list').innerHTML=data.items.length?data.items.map(e=>`<article class="audit-event"><div class="audit-time"><time>${date(e.at)}</time><span class="badge ${e.display_level==='error'?'danger':''}">${({info:'信息',warn:'提示',error:'异常'})[e.display_level]||esc(e.display_level)}</span></div><div><h3>${esc(actionNames[e.action]||e.action)} <span class="hint">${esc(e.rule_name||e.rule_id||'系统')}</span></h3><p>${esc(decisionNames[e.detail]||message(e.detail))}</p>${merchantEventHtml(e)}${retryEventHtml(e)}${e.data?.used!==undefined?`<div class="audit-metrics">并发 ${e.data.used} / 容量 ${e.data.capacity} · 可继续 ${e.data.usable_accounts} 个 · 缺口 ${e.data.suggested_quantity??e.data.quantity} / 可买 ${e.data.quantity}</div>`:''}${e.data?.reasons?.length?`<details><summary>查看触发条件与检测快照</summary>${triggerHtml(e.data)}</details>`:''}${e.data?.batch_id?'<div class="hint">批次 '+esc(e.data.batch_id)+'</div>':''}${e.data?.after?'<div class="hint">更新后：读取 '+e.data.after.check_seconds+' 秒；空池首购 '+(e.data.after.allow_empty_pool_purchase?'允许':'关闭')+'</div>':''}</div></article>`).join(''):'<div class="empty">没有匹配的日志。</div>';
}
async function loadRecords(){
  const seq=++recordsSeq,query=new URLSearchParams(new FormData($('#record-filter')));query.set('page',recordsPage);query.set('page_size','10');
  if(VIEW==='logs'){query.delete('state');query.delete('reason');}else query.delete('level');
  const data=await api(VIEW+'?'+query);if(seq!==recordsSeq)return;recordsData=data;
  if(VIEW==='logs')renderLogs(data);else renderPurchases(data);
  $('#record-page').textContent=`第 ${data.page} / ${Math.max(1,data.pages)} 页 · 共 ${data.total} 条`;
  $('#record-prev').disabled=data.page<=1;$('#record-next').disabled=data.page>=data.pages;
}
function openMonitoring(r){monitoringId=r.id;const f=$('#monitoring-form');f.reset();f.elements.check_seconds.value=r.config.check_seconds;f.elements.allow_empty_pool_purchase.value=String(r.config.allow_empty_pool_purchase);$('#monitoring-error').hidden=true;monitoringConsent();$('#monitoring').showModal();}
function monitoringConsent(){const r=state.rules.find(r=>r.id===monitoringId);$('#monitoring-accept').hidden=!(r?.enabled&&!r.config.allow_empty_pool_purchase&&$('#monitoring-form').elements.allow_empty_pool_purchase.value==='true');}
$('#monitoring-form').addEventListener('change',monitoringConsent);
$('#monitoring-form').addEventListener('submit',async e=>{e.preventDefault();const f=e.target,b=f.querySelector('[type=submit]');b.disabled=true;try{await api('rules/'+monitoringId+'/monitoring',{check_seconds:Number(f.elements.check_seconds.value),allow_empty_pool_purchase:f.elements.allow_empty_pool_purchase.value==='true',spending_accepted:f.elements.spending_accepted.checked});$('#monitoring').close();await refresh();notice('监控与首购设置已保存，规则开启/暂停状态保持。');}catch(err){$('#monitoring-error').hidden=false;$('#monitoring-error').textContent=err.message;}finally{b.disabled=false;}});
$('#record-filter').addEventListener('submit',e=>{e.preventDefault();recordsPage=1;loadRecords().catch(e=>notice(e.message,true));});
$('#record-prev').addEventListener('click',()=>{if(recordsPage>1){recordsPage--;loadRecords().catch(e=>notice(e.message,true));}});
$('#record-next').addEventListener('click',()=>{if(recordsPage<(recordsData?.pages||1)){recordsPage++;loadRecords().catch(e=>notice(e.message,true));}});
$('#refresh-records').addEventListener('click',e=>busy(e.currentTarget,()=>loadRecords()));
init();
