package config

import "testing"

func TestDemoRequiresExplicitOptIn(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value string
		want  bool
	}{
		{"unset", "", false},
		{"false", "false", false},
		{"unrecognized", "maybe", false},
		{"true", "true", true},
		{"one", "1", true},
		{"yes in capitals", "YES", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MOTH_DEMO", tt.value)
			c, err := Load("")
			if err != nil {
				t.Fatal(err)
			}
			if c.Demo != tt.want {
				t.Errorf("MOTH_DEMO=%q gives Demo=%t, want %t", tt.value, c.Demo, tt.want)
			}
		})
	}
}
