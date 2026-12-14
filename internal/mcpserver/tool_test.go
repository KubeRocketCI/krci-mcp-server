package mcpserver

import "testing"

func TestAnInputRuleThatCannotApplyPanics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		rules map[string]propertyRule
	}{
		{"rule for no input property", map[string]propertyRule{"deployement": dnsLabel}},
		{"negative maxLength", map[string]propertyRule{"deployment": {maxLength: -1}}},
		{"negative minLength", map[string]propertyRule{"deployment": {minLength: -1}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			defer func() {
				if recover() == nil {
					t.Error("inputSchema returned, want a panic")
				}
			}()

			inputSchema[listInput](tt.rules)
		})
	}
}
