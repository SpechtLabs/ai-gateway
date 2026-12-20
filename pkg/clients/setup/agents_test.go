package setup_test

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

var (
	// sized are models with the limits the gateway knows: both, one, none.
	sized = []setup.Model{
		{Name: "claude-opus-5-5", Label: "Claude Opus 5.5", Context: 1_000_000, Output: 128_000},
		{Name: "gpt-6.2-sol", Context: 400_000},
		{Name: "glm-5.3", Label: "GLM 5.3"},
	}

	withLimits = setup.Plan{Gateway: "https://ai.example.com/", Program: "/opt/tools/aigw", Models: sized}
)

const (
	openCodeNew = `{
  "identities": {
    "aigw": {
      "type": "command",
      "name": "AI gateway",
      "command": [
        "/opt/tools/aigw",
        "token",
        "--helper",
        "opencode"
      ]
    }
  },
  "providers": {
    "aigw": {
      "name": "AI gateway",
      "package": "@opencode/ai/providers/openai-compatible",
      "identity": "aigw",
      "settings": {
        "baseURL": "https://ai.example.com/v1"
      },
      "models": {
        "claude-opus-5-5": {
          "name": "Claude Opus 5.5",
          "limit": {
            "context": 1000000,
            "output": 128000
          }
        },
        "gpt-6.2-sol": {
          "name": "gpt-6.2-sol"
        },
        "glm-5.3": {
          "name": "GLM 5.3"
        }
      }
    }
  }
}
`

	kiloNew = `{
  "provider": {
    "aigw": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "AI gateway",
      "options": {
        "baseURL": "https://ai.example.com/v1",
        "apiKey": "{env:AIGW_API_KEY}"
      },
      "models": {
        "claude-opus-5-5": {
          "name": "Claude Opus 5.5",
          "limit": {
            "context": 1000000,
            "output": 128000
          }
        },
        "gpt-6.2-sol": {
          "name": "gpt-6.2-sol"
        },
        "glm-5.3": {
          "name": "GLM 5.3"
        }
      }
    }
  }
}
`

	piNew = `{
  "providers": {
    "aigw": {
      "name": "AI gateway",
      "baseUrl": "https://ai.example.com/v1",
      "api": "openai-completions",
      "apiKey": "!/opt/tools/aigw token",
      "compat": {
        "sendSessionAffinityHeaders": true,
        "sessionAffinityFormat": "openai"
      },
      "models": [
        {
          "id": "claude-opus-5-5",
          "name": "Claude Opus 5.5",
          "contextWindow": 1000000,
          "maxTokens": 128000
        },
        {
          "id": "gpt-6.2-sol",
          "name": "gpt-6.2-sol",
          "contextWindow": 400000
        },
        {
          "id": "glm-5.3",
          "name": "GLM 5.3"
        }
      ]
    }
  }
}
`

	zedNew = `{
  "language_models": {
    "openai_compatible": {
      "aigw": {
        "api_url": "https://ai.example.com/v1",
        "available_models": [
          {
            "name": "claude-opus-5-5",
            "display_name": "Claude Opus 5.5",
            "max_tokens": 1000000,
            "max_output_tokens": 128000
          },
          {
            "name": "gpt-6.2-sol",
            "display_name": "gpt-6.2-sol",
            "max_tokens": 400000
          },
          {
            "name": "glm-5.3",
            "display_name": "GLM 5.3",
            "max_tokens": 128000
          }
        ]
      }
    }
  }
}
`

	// zedOwn is a file as Zed makes it and a person keeps it: comments at
	// the top and behind values, a comma after the last member.
	zedOwn = `// Zed settings
//
// For information on how to configure Zed, see the documentation.
{
  "theme": "One Dark", // the dark one
  /* fonts */
  "buffer_font_size": 15,
  "language_models": {
    "openai_compatible": {
      // my own server
      "local": {
        "api_url": "http://127.0.0.1:8000/v1",
        "available_models": [],
      },
    },
  },
}
`

	zedOwnApplied = `// Zed settings
//
// For information on how to configure Zed, see the documentation.
{
  "theme": "One Dark", // the dark one
  /* fonts */
  "buffer_font_size": 15,
  "language_models": {
    "openai_compatible": {
      // my own server
      "local": {
        "api_url": "http://127.0.0.1:8000/v1",
        "available_models": [],
      },
      "aigw": {
        "api_url": "https://ai.example.com/v1",
        "available_models": []
      },
    },
  },
}
`

	// kiloOwn has a provider and a comment of the person's, and a comma
	// after every last member.
	kiloOwn = `{
  "$schema": "https://app.kilo.ai/config.json",
  "model": "vllm/qwen35", // my default
  "provider": {
    "vllm": {
      "options": { "baseURL": "http://127.0.0.1:8000/v1", "apiKey": "none" },
    },
  },
}
`
)

// TestAgents holds the cases of the programs that get the gateway as a
// provider of their own, with a list of models.
func TestAgents(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		client   setup.Client
		existing string
		plan     setup.Plan
		before   setup.Record
		// exact is the whole file. Empty checks want and gone instead.
		exact string
		want  []string
		gone  []string
	}{
		{name: "opencode: a new file", client: setup.OpenCode{}, plan: withLimits, exact: openCodeNew},
		{name: "kilo: a new file", client: setup.KiloCode{}, plan: withLimits, exact: kiloNew},
		{name: "pi: a new file", client: setup.Pi{}, plan: withLimits, exact: piNew},
		{name: "zed: a new file", client: setup.Zed{}, plan: withLimits, exact: zedNew},
		{name: "zed: comments and the commas after last members stay", client: setup.Zed{}, plan: bare, existing: zedOwn, exact: zedOwnApplied},
		{name: "kilo: the person's provider, model and comment stay", client: setup.KiloCode{}, plan: bare, existing: kiloOwn,
			want: []string{`"model": "vllm/qwen35", // my default`, `"options": { "baseURL": "http://127.0.0.1:8000/v1", "apiKey": "none" },` + "\n    },\n    \"aigw\": {", "        \"apiKey\": \"{env:AIGW_API_KEY}\"\n      }\n    },\n  },\n}\n"}},
		{name: "opencode: a key next to the identity leaves, and a model the person tuned keeps its extras", client: setup.OpenCode{}, plan: withLimits,
			existing: `{"providers":{"aigw":{"settings":{"apiKey":"sk-old","timeout":5},"models":{"glm-5.3":{"name":"old","capabilities":{"tools":false}}}}}}`,
			want:     []string{`"settings":{"timeout":5, "baseURL": "https://ai.example.com/v1"}`, `"glm-5.3":{"name":"GLM 5.3","capabilities":{"tools":false}}`}, gone: []string{"sk-old", `"name":"old"`}},
		{name: "opencode: a helper laid out by hand stays as it is", client: setup.OpenCode{}, plan: bare,
			existing: "{\n  \"identities\": {\n    \"aigw\": {\n      \"command\": [\"/opt/tools/aigw\", \"token\", \"--helper\", \"opencode\"]\n    }\n  }\n}\n",
			want:     []string{`"command": ["/opt/tools/aigw", "token", "--helper", "opencode"],`}},
		{name: "opencode: a model that is gone leaves, and the person's own stays", client: setup.OpenCode{}, plan: withLimits, before: setup.Record{Models: []string{"retired-1", "glm-5.3"}},
			existing: `{"providers":{"aigw":{"models":{"mine":{"name":"Mine"},"retired-1":{"name":"Retired"}}}}}`,
			want:     []string{`"mine":{"name":"Mine"}`, `"glm-5.3": {"name": "GLM 5.3"}`}, gone: []string{"retired-1"}},
		{name: "pi: a row that is gone leaves, and the person's own stays with its extras", client: setup.Pi{}, plan: withLimits, before: setup.Record{Models: []string{"retired-1", "glm-5.3"}},
			existing: `{"providers":{"aigw":{"models":[{"id":"mine"},{"id":"retired-1"},{"id":"glm-5.3","reasoning":true,"name":"old"}]}}}`,
			want:     []string{`{"id":"mine"},{"id":"glm-5.3","reasoning":true,"name":"GLM 5.3"}, {"id":"claude-opus-5-5", "name": "Claude Opus 5.5", "contextWindow": 1000000, "maxTokens": 128000}`}, gone: []string{"retired-1"}},
		{name: "pi: a path with a space is quoted for the shell", client: setup.Pi{}, plan: setup.Plan{Gateway: "https://ai.example.com", Program: "/Users/Eva Example/bin/aigw"},
			want: []string{`"apiKey": "!'/Users/Eva Example/bin/aigw' token"`}},
		{name: "zed: a window the person corrected stays while the gateway names none", client: setup.Zed{}, plan: withLimits,
			existing: `{"language_models":{"openai_compatible":{"aigw":{"api_url":"https://ai.example.com/v1","available_models":[{"name":"glm-5.3","max_tokens":64000},{"name":"gpt-6.2-sol","max_tokens":1}]}}}}`,
			want:     []string{`{"name":"glm-5.3","max_tokens":64000, "display_name": "GLM 5.3"}`, `{"name":"gpt-6.2-sol","max_tokens":400000,`}},
		{name: "zed: without models the rows of the last run leave", client: setup.Zed{}, plan: bare, before: setup.Record{Models: []string{"glm-5.3"}},
			existing: `{"language_models":{"openai_compatible":{"aigw":{"api_url":"https://old.example.com/v1","available_models":[{"name":"mine","max_tokens":1},{"name":"glm-5.3","max_tokens":2}]}}}}`,
			want:     []string{`"api_url":"https://ai.example.com/v1","available_models":[{"name":"mine","max_tokens":1}]`}, gone: []string{"glm-5.3", "old.example.com"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, record, applyErr := tc.client.Apply([]byte(tc.existing), tc.plan, tc.before)
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			got := string(written)
			if tc.exact != "" && got != tc.exact {
				t.Errorf("got\n%s\nwant\n%s", got, tc.exact)
			}

			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("the file lacks %s:\n%s", want, got)
				}
			}

			for _, gone := range tc.gone {
				if strings.Contains(got, gone) {
					t.Errorf("the file still holds %s:\n%s", gone, got)
				}
			}

			if again, _, _ := tc.client.Apply(written, tc.plan, record); string(again) != got {
				t.Errorf("a second Apply changed the file:\n%s", again)
			}

			if len(record.Models) != len(tc.plan.Models) {
				t.Errorf("the Record names the models %v, want those of the plan", record.Models)
			}
		})
	}
}

// TestAgentsRemove checks that the person's file comes back byte for byte.
func TestAgentsRemove(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client setup.Client
		own    string
		record setup.Record
		// want is what Remove leaves. Empty means own.
		want string
	}{
		{name: "zed: comments and commas", client: setup.Zed{}, own: zedOwn},
		{name: "kilo: comments and commas", client: setup.KiloCode{}, own: kiloOwn},
		{name: "opencode: a file with other settings", client: setup.OpenCode{}, own: "{\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"model\": \"anthropic/claude-opus-5-5\"\n}\n"},
		{name: "opencode: an empty file", client: setup.OpenCode{}, own: "{}\n"},
		{name: "zed: an empty file", client: setup.Zed{}, own: "{}\n"},
		{name: "pi: a file of the person's keeps the list Pi insists on", client: setup.Pi{}, own: "{\n  \"providers\": {}\n}\n"},
		{name: "pi: a file this package made is empty again", client: setup.Pi{}, own: "", record: setup.Record{Created: true}, want: "{}\n"},
		{name: "pi: without the Record the list stays", client: setup.Pi{}, own: "", want: "{\n  \"providers\": {}\n}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, record, applyErr := tc.client.Apply([]byte(tc.own), withLimits, setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			record.Created = tc.record.Created

			want := tc.want
			if want == "" {
				want = tc.own
			}

			removed, removeErr := tc.client.Remove(written, record)
			if removeErr != nil || string(removed) != want {
				t.Errorf("Remove() = %v\n%s\nwant\n%s", removeErr, removed, want)
			}
		})
	}
}

func TestAgentsCheck(t *testing.T) {
	t.Parallel()

	started := func(name string) (string, bool) { return "a-token", slices.Contains(setup.Variables(), name) }

	cases := []struct {
		name   string
		client setup.Client
		plan   setup.Plan
		lookup setup.Lookup
		// written is the file after Apply, for the checks that read it.
		written string
		want    []string
	}{
		{name: "opencode says which version runs the helper", client: setup.OpenCode{}, plan: plan, lookup: nothing, want: []string{"version 2.6"}},
		{name: "opencode says that providers of version 1 stay", client: setup.OpenCode{}, plan: plan, lookup: nothing, written: `{"provider":{"mine":{}}}`, want: []string{"version 2.6", "OpenCode 2 reads both"}},
		{name: "pi has nothing to say", client: setup.Pi{}, plan: plan, lookup: nothing},
		{name: "kilo is started with the token", client: setup.KiloCode{}, plan: plan, lookup: nothing, want: []string{"`aigw run -- kilo`"}},
		{name: "kilo started by `aigw run` has nothing to say", client: setup.KiloCode{}, plan: plan, lookup: started},
		{name: "zed is started with the token, and gets a number for a window nobody knows", client: setup.Zed{}, plan: withLimits, lookup: nothing,
			want: []string{"`aigw run -- zed`", "the context window of glm-5.3 is"}},
		{name: "zed started by `aigw run`, with every window known", client: setup.Zed{}, plan: setup.Plan{Gateway: plan.Gateway, Models: sized[:2]}, lookup: started},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			findings := tc.client.Check([]byte(tc.written), tc.plan, tc.lookup)
			if len(findings) != len(tc.want) {
				t.Fatalf("Check() = %+v, want %d findings", findings, len(tc.want))
			}

			for position, want := range tc.want {
				if findings[position].Severity != setup.Note || !strings.Contains(findings[position].Text, want) {
					t.Errorf("finding %d = %+v, want a note with %q", position, findings[position], want)
				}
			}
		})
	}
}

func TestAgentsPaths(t *testing.T) {
	t.Parallel()

	moved := func(name string) (string, bool) { return "/moved/" + name, true }

	zed, zedMoved := "/home/eva/.config/zed/settings.json", "/moved/FLATPAK_XDG_CONFIG_HOME/zed/settings.json"

	switch runtime.GOOS {
	case "darwin":
		zedMoved = zed
	case "windows":
		t.Skip("the paths of this table are those of Linux and macOS")
	}

	cases := []struct {
		client setup.Client
		lookup setup.Lookup
		want   string
	}{
		{client: setup.OpenCode{}, lookup: nothing, want: "/home/eva/.config/opencode/opencode.jsonc"},
		{client: setup.OpenCode{}, lookup: moved, want: "/moved/OPENCODE_CONFIG_DIR/opencode.jsonc"},
		{client: setup.OpenCode{}, lookup: func(name string) (string, bool) { return "/moved/xdg", name == "XDG_CONFIG_HOME" }, want: "/moved/xdg/opencode/opencode.jsonc"},
		{client: setup.KiloCode{}, lookup: nothing, want: "/home/eva/.config/kilo/kilo.jsonc"},
		{client: setup.KiloCode{}, lookup: moved, want: "/moved/XDG_CONFIG_HOME/kilo/kilo.jsonc"},
		{client: setup.Pi{}, lookup: nothing, want: "/home/eva/.pi/agent/models.json"},
		{client: setup.Pi{}, lookup: moved, want: "/moved/PI_CODING_AGENT_DIR/models.json"},
		{client: setup.Zed{}, lookup: nothing, want: zed},
		{client: setup.Zed{}, lookup: moved, want: zedMoved},
	}

	for _, tc := range cases {
		if got := tc.client.Path("/home/eva", tc.lookup); got != tc.want {
			t.Errorf("%s: Path() = %s, want %s", tc.client.Name(), got, tc.want)
		}
	}
}

// A program that already has a file without the `c` keeps it.
func TestAgentsPreferTheFileThatIsThere(t *testing.T) {
	t.Parallel()

	for _, client := range []setup.Client{setup.OpenCode{}, setup.KiloCode{}} {
		home := t.TempDir()
		lookup := func(name string) (string, bool) { return home, name == "XDG_CONFIG_HOME" }

		fresh := client.Path(home, lookup)
		plain := strings.TrimSuffix(fresh, "c")
		mustWrite(t, plain, "{}\n", 0o600)

		if got := client.Path(home, lookup); got != plain {
			t.Errorf("%s: Path() = %s, want the file that is there, %s", client.Name(), got, plain)
		}

		mustWrite(t, fresh, "{}\n", 0o600)

		if got := client.Path(home, lookup); got != fresh {
			t.Errorf("%s: Path() = %s, want %s once both are there", client.Name(), got, fresh)
		}
	}
}

// A machine with the file of a Kilo before 1.0 gets a note to update.
func TestKiloBeforeVersionOne(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	mustWrite(t, home+"/.kilocode/cli/config.json", "{}\n", 0o600)

	lookup := func(name string) (string, bool) {
		switch name {
		case "HOME":
			return home, true
		case setup.TokenVariable:
			return "a-token", true
		default:
			return "", false
		}
	}

	findings := setup.KiloCode{}.Check(nil, plan, lookup)
	if len(findings) != 1 || findings[0].Severity != setup.Note || !strings.Contains(findings[0].Text, "before version 1.0") {
		t.Errorf("Check() = %+v, want one note about the old Kilo", findings)
	}
}
