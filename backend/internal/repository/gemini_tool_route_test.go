package repository
import("testing";"time";"context";"github.com/alicebob/miniredis/v2";"github.com/redis/go-redis/v9";"github.com/stretchr/testify/require")
func TestToolRouteAtomicConflictAndExpiry(t *testing.T){
 s:=miniredis.RunT(t);r:=redis.NewClient(&redis.Options{Addr:s.Addr()});defer r.Close()
 c:=&gatewayCache{rdb:r};ctx:=context.Background();k:="gemini-tool-parent:v1:fixture"
 for _,v:=range []int64{7,7,8,7}{
  require.NoError(t,c.RecordToolRoute(ctx,58,k,v,15*time.Minute))
 }
 x,err:=c.GetSessionAccountID(ctx,58,k);require.NoError(t,err);require.Equal(t,int64(-1),x)
 _,err=c.GetSessionAccountID(ctx,140,k);require.Error(t,err)
 s.FastForward(16*time.Minute);_,err=c.GetSessionAccountID(ctx,58,k);require.Error(t,err)
}
