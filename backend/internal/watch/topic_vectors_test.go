package watch

import (
	"encoding/json"
	"os"
	"testing"
)

// TestTopicVectors checks the topic vectors that the frontend's topic
// validation (src/core/live/topics.ts) is tested against, so that both
// accept the same topics.
func TestTopicVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/topics.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Topics []struct {
			Topic    string `json:"topic"`
			Resource bool   `json:"resource"`
			Internal bool   `json:"internal"`
		} `json:"topics"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Topics) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range doc.Topics {
		if got := ValidTopic(v.Topic); got != v.Resource {
			t.Errorf("ValidTopic(%q) = %v, vector says %v", v.Topic, got, v.Resource)
		}
		if got := IsInternalTopic(v.Topic); got != v.Internal {
			t.Errorf("IsInternalTopic(%q) = %v, vector says %v", v.Topic, got, v.Internal)
		}
	}
}
