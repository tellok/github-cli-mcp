package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type flagDoc struct {
	Name, Usage, Kind, Shorthand string
	Default                      string `json:"default_text"`
	Required                     bool
	Enum                         []string
}

type commandDoc struct {
	Path                        []string
	Usage, Short, Long, Example string
	Aliases                     []string
	JSONFields                  []string `json:"json_fields"`
	Raw                         bool
	Flags                       []flagDoc
}

// Immutable, generated in the image build from the packaged gh version.
var catalogPath = "/usr/local/share/github-cli-mcp/catalog.json"
var loadCatalogOnce sync.Once
var compiledCatalog []commandDoc

func nativeCommands() []commandDoc {
	loadCatalogOnce.Do(func() {
		data, err := os.ReadFile(catalogPath)
		if err == nil {
			if err = json.Unmarshal(data, &compiledCatalog); err != nil {
				fmt.Fprintln(os.Stderr, "invalid generated gh command catalog")
				compiledCatalog = nil
			}
		}
	})
	return compiledCatalog
}

func (c commandDoc) name() string {
	return "github_gh_" + strings.ReplaceAll(strings.Join(c.Path, "_"), "-", "_")
}

func (f flagDoc) property() M {
	p := M{"type": "string", "description": f.Usage}
	if f.Shorthand != "" {
		p["description"] = f.Usage + " (short: -" + f.Shorthand + ")"
	}
	switch f.Kind {
	case "bool":
		p["type"] = "boolean"
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "count":
		p["type"] = "integer"
		bits := strconv.IntSize
		switch {
		case strings.HasSuffix(f.Kind, "64"):
			bits = 64
		case strings.HasSuffix(f.Kind, "32"):
			bits = 32
		case strings.HasSuffix(f.Kind, "16"):
			bits = 16
		case strings.HasSuffix(f.Kind, "8"):
			bits = 8
		}
		if f.Kind[0] == 'u' {
			p["minimum"] = uint64(0)
			p["maximum"] = uint64(1)<<bits - 1
		} else {
			p["minimum"] = -(int64(1) << (bits - 1))
			p["maximum"] = int64((uint64(1) << (bits - 1)) - 1)
		}
	case "float32", "float64":
		p["type"] = "number"
	case "stringSlice", "stringArray":
		p["type"] = "array"
		p["items"] = M{"type": "string"}
	}
	if len(f.Enum) > 0 {
		if p["type"] == "array" {
			p["items"].(M)["enum"] = f.Enum
		} else {
			p["enum"] = f.Enum
		}
	}
	return p
}

func cliOutputSchema() M {
	p := M{
		"exit_code":       M{"type": "integer", "description": "Native gh process exit status."},
		"stdout":          M{"type": "string", "description": "Original output rendered by gh; shape depends on the command and output flags."},
		"stdout_encoding": M{"type": "string", "enum": []string{"utf-8", "base64"}},
		"stderr":          M{"type": "string"},
		"truncated":       M{"type": "boolean"},
		"error":           M{"type": "string"},
	}
	return M{"type": "object", "properties": p, "required": []string{"exit_code", "stdout", "stdout_encoding", "stderr", "truncated"}, "additionalProperties": false}
}

func (c commandDoc) definition() M {
	p := cliSchema()["properties"].(M)
	argDesc := "Positional arguments in upstream CLI order. Native usage: " + c.Usage
	if c.Raw {
		argDesc = "Original argv tokens after the command. Native usage: " + c.Usage
	}
	p["args"] = M{"type": "array", "items": M{"type": "string"}, "description": argDesc}
	need := []string{}
	jsonFieldsInSchema := make(map[string]bool)
	if !c.Raw {
		fp, required := M{}, []string{}
		for _, f := range c.Flags {
			property := f.property()
			fp[f.Name] = property
			if f.Name == "json" {
				if items, ok := property["items"].(M); ok {
					if values, ok := items["enum"].([]string); ok {
						for _, value := range values {
							jsonFieldsInSchema[value] = true
						}
					}
				}
			}
			if f.Required {
				required = append(required, f.Name)
			}
		}
		if len(fp) > 0 {
			flags := M{"type": "object", "properties": fp, "additionalProperties": false, "description": "Upstream gh flags keyed by their long name, without the leading dashes."}
			if len(required) > 0 {
				flags["required"] = required
				need = append(need, "flags")
			}
			p["flags"] = flags
		}
	}
	desc := strings.TrimSpace(c.Short)
	if desc == "" {
		desc = c.Usage
	} else {
		desc += ". Usage: " + c.Usage
	}
	// Keep the complete upstream catalog in _meta. In the public prose,
	// only list fields the generated flags.json schema cannot express.
	if c.name() == "github_gh_repo_list" && jsonFieldsInSchema["stargazerCount"] {
		desc += " Prefer this typed tool over github_cli_repo when listing repositories or comparing stars. To include star counts, select stargazerCount in flags.json."
	}
	var undocumentedJSONFields []string
	for _, value := range c.JSONFields {
		if !jsonFieldsInSchema[value] {
			undocumentedJSONFields = append(undocumentedJSONFields, value)
		}
	}
	if len(undocumentedJSONFields) > 0 {
		desc += ". Native --json fields not listed in the input schema: " + strings.Join(undocumentedJSONFields, ", ") + ". Upstream does not declare field types in the command definition."
	}
	return M{"name": c.name(), "description": desc, "inputSchema": M{"type": "object", "properties": p, "required": need, "additionalProperties": false},
		"outputSchema": cliOutputSchema(),
		"annotations":  M{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
		"_meta":        M{"io.github.tellok/github-cli": c}}
}

func (f flagDoc) tokens(v any) ([]any, error) {
	fail := func() ([]any, error) {
		return nil, fmt.Errorf("invalid value for --%s (native type %s)", f.Name, f.Kind)
	}
	values := []string{}
	switch f.property()["type"] {
	case "array":
		a, ok := v.([]any)
		if !ok {
			return fail()
		}
		for _, x := range a {
			s, ok := x.(string)
			if !ok {
				return fail()
			}
			values = append(values, s)
		}
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return fail()
		}
		values = append(values, strconv.FormatBool(b))
	case "integer", "number":
		n, ok := v.(json.Number)
		if !ok {
			return fail()
		}
		if f.property()["type"] == "integer" {
			bits := strconv.IntSize
			for _, size := range []int{8, 16, 32, 64} {
				if strings.HasSuffix(f.Kind, strconv.Itoa(size)) {
					bits = size
					break
				}
			}
			var err error
			if f.Kind[0] == 'u' {
				_, err = strconv.ParseUint(n.String(), 10, bits)
			} else {
				_, err = strconv.ParseInt(n.String(), 10, bits)
			}
			if err != nil {
				return fail()
			}
		} else {
			bits := 64
			if f.Kind == "float32" {
				bits = 32
			}
			if _, err := strconv.ParseFloat(n.String(), bits); err != nil {
				return fail()
			}
		}
		values = append(values, n.String())
	default:
		s, ok := v.(string)
		if !ok {
			return fail()
		}
		values = append(values, s)
	}
	out := []any{}
	for _, s := range values {
		if strings.ContainsRune(s, 0) {
			return fail()
		}
		if len(f.Enum) > 0 {
			ok := false
			for _, e := range f.Enum {
				ok = ok || s == e
			}
			if !ok {
				return fail()
			}
		}
	}
	if f.Kind == "stringSlice" && len(values) > 0 {
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		if err := w.Write(values); err != nil {
			return fail()
		}
		w.Flush()
		values = []string{strings.TrimSuffix(b.String(), "\n")}
	}
	for _, s := range values {
		out = append(out, "--"+f.Name+"="+s)
	}
	return out, nil
}

func (c commandDoc) prepare(a M) (M, error) {
	for k := range a {
		if k != "args" && k != "flags" && k != "input" && k != "cwd" {
			return nil, fmt.Errorf("unknown field: %s", k)
		}
	}
	argv := []any{}
	byFlag := map[string]flagDoc{}
	for _, f := range c.Flags {
		byFlag[f.Name] = f
	}
	flags := M{}
	if raw, ok := a["flags"]; ok {
		if c.Raw {
			return nil, fmt.Errorf("this command expects native argv only")
		}
		var wellTyped bool
		flags, wellTyped = raw.(map[string]any)
		if !wellTyped || flags == nil {
			return nil, fmt.Errorf("flags must be an object")
		}
	}
	if !c.Raw {
		for _, f := range c.Flags {
			if _, ok := flags[f.Name]; f.Required && !ok {
				return nil, fmt.Errorf("missing required flag --%s", f.Name)
			}
		}
		keys := []string{}
		for k := range flags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			f, ok := byFlag[k]
			if !ok {
				return nil, fmt.Errorf("unknown flag --%s", k)
			}
			t, err := f.tokens(flags[k])
			if err != nil {
				return nil, err
			}
			argv = append(argv, t...)
		}
	}
	if raw, ok := a["args"]; ok {
		pos, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("args must be an array of strings")
		}
		if !c.Raw && len(pos) > 0 {
			argv = append(argv, "--")
		}
		argv = append(argv, pos...)
	}
	out := M{"args": argv}
	for _, k := range []string{"input", "cwd"} {
		if v, ok := a[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (c commandDoc) invoke(ctx context.Context, bin string, params json.RawMessage) M {
	var p struct{ Arguments M }
	d := json.NewDecoder(bytes.NewReader(params))
	d.UseNumber()
	if err := d.Decode(&p); err != nil {
		return toolResult("invalid command arguments", true)
	}
	a, e := c.prepare(p.Arguments)
	if e != nil {
		return toolResult(e.Error(), true)
	}
	return invokeCLI(ctx, bin, c.Path, a)
}
