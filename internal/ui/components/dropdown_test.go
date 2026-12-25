package components

import "testing"

func TestDropdownPlacement(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		n         int
		room      Room
		wantRows  int
		wantAbove bool
	}{
		{"fits below", 3, Room{Above: 500, Below: 100}, 3, false},
		{"long list is capped", 100, Room{Above: 0, Below: 900}, dropdownMaxRows, false},
		{"opens upward when only that fits", 5, Room{Above: 300, Below: 40}, 5, true},
		{"fits neither way, more room below", 8, Room{Above: 50, Below: 90}, 4, false},
		{"fits neither way, more room above", 8, Room{Above: 90, Below: 50}, 4, true},
		{"unknown room still shows a row", 8, Room{}, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rows, above := dropdownPlacement(tt.n, 20, 10, tt.room)
			if rows != tt.wantRows || above != tt.wantAbove {
				t.Errorf("got (%d, %v), want (%d, %v)", rows, above, tt.wantRows, tt.wantAbove)
			}
		})
	}
}
