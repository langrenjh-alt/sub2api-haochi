package repository

import (
	"reflect"
	"testing"
)

func TestSmartWSCacheReclamationAvailable(t *testing.T) {
	opts := reqClientOptions{}
	if _, err := getSharedReqClient(opts); err != nil {
		t.Fatal(err)
	}
	entry, ok := sharedReqClients.Load(buildReqClientKey(opts))
	if !ok {
		t.Fatal("client not cached")
	}
	v := reflect.ValueOf(entry)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	tracks := v.Kind() == reflect.Struct && v.FieldByName("lastUsed").IsValid()
	t.Logf("cache_entry_tracks_last_used=%v", tracks)
	if !tracks {
		t.Fatal("idle client reclamation metadata absent")
	}
}
