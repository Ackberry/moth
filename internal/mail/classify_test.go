package mail

import "testing"

func TestClassifyKeywords(t *testing.T) {
	cases := []struct {
		subject, body, want string
	}{
		{"Received", "We have received your report. Request number TECO-10001.", KindConfirmation},
		{"Update", "A technician has been scheduled for Tuesday.", KindUpdate},
		{"Done", "Your request is now closed. The repair is complete.", KindClosed},
		{"Both", "We have received your request and it is now closed.", KindClosed},
		{"Hello", "Thanks for the sunshine.", KindOther},
	}
	for _, tc := range cases {
		if got := ClassifyKeywords(tc.subject, tc.body); got != tc.want {
			t.Errorf("%q/%q = %s, want %s", tc.subject, tc.body, got, tc.want)
		}
	}
}

func TestExtractRequestNumber(t *testing.T) {
	got := ExtractRequestNumber("Request", "Your request number is TECO-10001. Moth case moth-abc.", "moth-abc")
	if got != "TECO-10001" {
		t.Fatalf("got %q", got)
	}
	if ExtractRequestNumber("", "nothing here", "") != "" {
		t.Fatal("expected no number")
	}
}

func TestContainsID(t *testing.T) {
	if !ContainsID("see FW56 today", "FW56") {
		t.Fatal("missed FW56")
	}
	if ContainsID("FW5600 is different", "FW56") {
		t.Fatal("matched inside a longer token")
	}
}
