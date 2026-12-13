package service

import("context";"testing")
type jsonoptStartupCache struct {ConcurrencyCache; calls int}
func(c *jsonoptStartupCache) CleanupStaleProcessSlots(context.Context,string)error{c.calls++;return nil}
func TestJSONOptRollingPreservesOtherProcessSlots(t *testing.T){
 for _,v:=range []string{"","0","1"}{t.Run("flag="+v,func(t *testing.T){t.Setenv("SUB2API_ROLLING_OVERLAP",v);c:=&jsonoptStartupCache{};ProvideConcurrencyService(c,nil,nil);want:=1;if v=="1"{want=0};if c.calls!=want{t.Fatalf("cleanup calls=%d want=%d",c.calls,want)}})}
}
