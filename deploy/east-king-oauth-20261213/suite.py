import json,subprocess,sys,pathlib,os,collections
d=pathlib.Path(__file__).resolve().parent
target=sys.argv[1]
root={'BASELINE':d.parent/'smartws-ui-20261211','MODIFIED':d}[target]
args=['go','test','-p','4','-tags=unit','-mod=readonly','-vet=off','-count=1','-timeout=350s','-json','-run','^Test(OpenAI|SmartWS|GroupSmartWS|SameAccountRetry|EffectiveSameAccount|HandleOpenAI|EastWrappedOAuth|TempUnscheduleOpenAI|ClassifyUpstreamTransportError|GroupRateLimit|Group429|FailoverState|FailoverLoop|ShouldStopOpenAI|Account_IsSchedulable|MultiAgentV2|KingAlignment|RefundConcurrency|SIWC|CoderOpenAIWSClientConn|NormalizeOpenAIWSRoutingAffinity|RateLimitService|RateLimit429)']+'./internal/service ./internal/handler ./internal/pkg/smartws ./internal/repository ./internal/handler/admin ./internal/pkg/openai ./internal/pkg/apicompat ./cmd/server'.split()
print(subprocess.list2cmdline(args),flush=True)
log=d/(target+'.jsonl')
with log.open('wb') as out:rc=subprocess.call(args,cwd=root/'backend',stdout=out,stderr=subprocess.STDOUT)
print('exit='+str(rc))
subprocess.run([sys.executable,str(d/'results.py'),str(log)])
sys.exit(rc)
