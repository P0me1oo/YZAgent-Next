package kernel

import (
	"fmt"
	"reflect"
	"testing"
)

func TestUserUsageIPBoundsAndDedup(t *testing.T) {
	row := UserConnections{}
	row.AddConnections("8.8.8.8", 2)
	row.AddConnections("::ffff:8.8.8.8", 1)
	row.AddConnections("192.0.2.1", 4)
	row.AddConnections("127.0.0.1", 5)
	row.AddConnections("2606:4700:4700::1", 3)
	row.AddAddress("2606:4700:4700::2")
	if got := row.Addresses(); !reflect.DeepEqual(got, []string{"2606:4700:4700::1", "2606:4700:4700::2", "8.8.8.8"}) {
		t.Fatalf("unexpected addresses: %v", got)
	}
	counts := row.IPConnections()
	wantCounts := map[string]int{"8.8.8.8": 3, "2606:4700:4700::1": 3, "2606:4700:4700::2": 0}
	if !reflect.DeepEqual(counts, wantCounts) {
		t.Fatalf("unexpected IP connections: %v", counts)
	}
	counts["8.8.8.8"] = 99
	if row.IPConnections()["8.8.8.8"] != 3 {
		t.Fatal("returned map mutated internal state")
	}
	for i := 0; i < 256; i++ {
		row.AddConnections(fmt.Sprintf("8.8.4.%d", i), 1)
	}
	if row.Addresses() != nil || row.IPConnections() != nil {
		t.Fatal("truncated list looked complete")
	}
}
