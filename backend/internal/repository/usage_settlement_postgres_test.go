//go:build unit
package repository
import ("context";"database/sql";"encoding/json";"os";"strings";"testing";"time";"github.com/Wei-Shaw/sub2api/internal/service";_ "github.com/lib/pq";"github.com/stretchr/testify/require")
func TestUsageSettlementPostgresRoundTrip(t *testing.T) {
 dsn:=os.Getenv("TEST_USAGE_SETTLEMENT_DSN");if dsn=="" {t.Skip("explicit PostgreSQL temp-table fixture required")}
 db,err:=sql.Open("postgres",dsn);require.NoError(t,err);defer db.Close();db.SetMaxOpenConns(1)
 columns:=strings.Split(usageLogSelectColumns,",");require.Len(t,columns,len(usageLogInsertArgTypes)+1)
 ddl:="CREATE TEMP TABLE usage_logs (id bigserial PRIMARY KEY"
 for i,c:=range columns[1:] {ddl+=","+strings.TrimSpace(c)+" "+usageLogInsertArgTypes[i]}
 ddl+=",UNIQUE(request_id,api_key_id))";_,err=db.Exec(ddl);require.NoError(t,err)
 r:=&usageLogRepository{sql:db};ctx:=context.Background();round:=&service.UsageSettlement{Status:"aggregate",RoundID:"round_dbtest",Part:3,DurationMS:24958}
 for i,method:=range []string{"single","no_result","batch","best_effort"} {
  log:=&service.UsageLog{UserID:1,APIKeyID:2,AccountID:3,RequestID:method,Model:"gemini-4-hydrogen",CreatedAt:time.Now(),InputTokens:9679,OutputTokens:4903,CacheReadTokens:40161,UsageSettlement:round}
  p:=prepareUsageLogInsert(log)
  switch i {
  case 0:_,err=r.createSingle(ctx,db,log)
  case 1:err=execUsageLogInsertNoResult(ctx,db,p)
  case 2:q,args:=buildUsageLogBatchInsertQuery([]string{method},map[string]usageLogInsertPrepared{method:p});var raw []byte;err=db.QueryRow(q,args...).Scan(&raw);require.True(t,json.Valid(raw))
  case 3:q,args:=buildUsageLogBestEffortInsertQuery([]usageLogInsertPrepared{p});_,err=db.Exec(q,args...)
  };require.NoError(t,err,method)
  got,err:=scanUsageLog(db.QueryRow("SELECT "+usageLogSelectColumns+" FROM usage_logs WHERE request_id=$1",method));require.NoError(t,err);require.Equal(t,round,got.UsageSettlement);require.Equal(t,4903,got.OutputTokens);require.Equal(t,40161,got.CacheReadTokens)
 }
 _,err=db.Exec("INSERT INTO usage_logs(request_id,api_key_id,usage_settlement) VALUES('legacy',2,NULL)");require.NoError(t,err)
 var count int;err=db.QueryRow("SELECT count(*) FROM usage_logs WHERE usage_settlement IS NULL").Scan(&count);require.NoError(t,err);require.Equal(t,1,count)
 t.Log("POSTGRES_SETTLEMENT=PASS; insert/read/single/batch/best-effort; legacy nullable; tokens unchanged")
}
