package main

import (
	"strings"
	"testing"

	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/store"
)

func TestCheckProductionData(t *testing.T) {
	for _, tt := range []struct {
		name    string
		stored  []cases.Case
		demo    bool
		wantErr string
	}{
		{name: "empty directory"},
		{name: "real cases only", stored: []cases.Case{{ID: "real-1"}}},
		{name: "demo case in production", stored: []cases.Case{{ID: "real-1"}, {ID: "sample-1", Demo: true}}, wantErr: "1 case(s) flagged demo"},
		{name: "demo case with demo opted in", stored: []cases.Case{{ID: "sample-1", Demo: true}}, demo: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for i := range tt.stored {
				if err := st.Put(&tt.stored[i]); err != nil {
					t.Fatal(err)
				}
			}
			err = checkProductionData(st, tt.demo)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("checkProductionData() = %v, want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("checkProductionData() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}
