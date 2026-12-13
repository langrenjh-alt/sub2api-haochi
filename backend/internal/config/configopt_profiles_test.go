package config
import("testing";"fmt";"github.com/stretchr/testify/require")
func TestConfigOptHardwareProfiles(t *testing.T){
 for _,p:=range []struct{n string;db,di,rp,ri int}{{"east",96,16,256,16},{"admin",64,16,64,8},{"images",32,8,64,8},{"text",64,16,256,16}}{
 t.Run(p.n,func(t *testing.T){resetViperWithJWTSecret(t);for k,v:=range map[string]int{"DATABASE_MAX_OPEN_CONNS":p.db,"DATABASE_MAX_IDLE_CONNS":p.di,"DATABASE_CONN_MAX_LIFETIME_MINUTES":30,"DATABASE_CONN_MAX_IDLE_TIME_MINUTES":5,"REDIS_POOL_SIZE":p.rp,"REDIS_MIN_IDLE_CONNS":p.ri}{t.Setenv(k,fmt.Sprint(v))};c,e:=Load();require.NoError(t,e);require.Equal(t,p.db,c.Database.MaxOpenConns);require.Equal(t,p.di,c.Database.MaxIdleConns);require.Equal(t,p.rp,c.Redis.PoolSize);require.Equal(t,p.ri,c.Redis.MinIdleConns)})
 }
}
