package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestNativeCommandFlagForwarding(t *testing.T) {
	d := commandDoc{Path: []string{"pr", "view"}, Flags: []flagDoc{
		{Name: "web", Kind: "bool"}, {Name: "direction", Kind: "string", Enum: []string{"up", "down"}, Required: true},
		{Name: "values", Kind: "stringSlice"}, {Name: "items", Kind: "stringArray"}, {Name: "limit", Kind: "uint8"},
	}}
	run, err := d.prepare(M{"args": []any{"123"}, "flags": M{"web": false, "direction": "up", "values": []any{"a,b", "c"}, "items": []any{"x,y", "z"}, "limit": json.Number("255")}})
	if err != nil {
		t.Fatal(err)
	}
	want := []any{"--direction=up", "--items=x,y", "--items=z", "--limit=255", `--values="a,b",c`, "--web=false", "--", "123"}
	if !reflect.DeepEqual(run["args"], want) {
		t.Fatalf("got %#v want %#v", run["args"], want)
	}
	for _, m := range []M{{}, {"direction": "sideways"}, {"direction": "down", "fake": true}, {"direction": "down", "web": "false"}, {"direction": "down", "limit": json.Number("256")}} {
		if _, err := d.prepare(M{"flags": m}); err == nil {
			t.Errorf("accepted invalid flags %v", m)
		}
	}
}

func TestNativeRawCommandsPreserveArgs(t *testing.T) {
	c := commandDoc{Raw: true}
	raw := []any{"--native-flag", "argument"}
	got, err := c.prepare(M{"args": raw})
	if err != nil || !reflect.DeepEqual(got["args"], raw) {
		t.Fatalf("%v %v", got, err)
	}
}
