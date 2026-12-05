package main

import (
	"encoding/json"
	"reflect"
	"strings"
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

func TestNativeJSONFieldsAreNotRepeatedInToolProse(t *testing.T) {
	fields := []string{"fieldWithLongName", "anotherUpstreamField"}
	const usage = "Output JSON with the specified fields"
	command := commandDoc{
		Path: []string{"repo", "list"}, Short: "List repositories", Usage: "gh repo list [flags]",
		JSONFields: fields, Flags: []flagDoc{{Name: "json", Kind: "stringSlice", Usage: usage, Enum: fields}},
	}

	tool := command.definition()
	if got := tool["description"].(string); got != "List repositories. Usage: gh repo list [flags]" {
		t.Fatalf("unexpected tool description: %q", got)
	}
	input := tool["inputSchema"].(M)["properties"].(M)
	property := input["flags"].(M)["properties"].(M)["json"].(M)
	if property["description"] != usage || property["type"] != "array" ||
		!reflect.DeepEqual(property["items"].(M)["enum"], fields) {
		t.Fatalf("lost native flag metadata: %#v", property)
	}
	if metadata := tool["_meta"].(M)["io.github.tellok/github-cli"].(commandDoc); !reflect.DeepEqual(metadata.JSONFields, fields) {
		t.Fatalf("lost catalog fields: %#v", metadata)
	}

	command.Flags[0].Enum = fields[:1]
	if got := command.definition()["description"].(string); strings.Contains(got, fields[0]) || !strings.Contains(got, fields[1]) {
		t.Fatalf("description must only retain fields missing from the enum: %q", got)
	}
	command.Raw = true
	if got := command.definition()["description"].(string); !strings.Contains(got, strings.Join(fields, ", ")) {
		t.Fatalf("raw commands have no flag schema to hold fields: %q", got)
	}
}
