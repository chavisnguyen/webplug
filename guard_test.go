package main

import "testing"

func TestGuard(t *testing.T) {
	p := &Profile{Name: "t", Cfg: Config{RatePerMin: 2}}
	for i := 0; i < 2; i++ {
		if code, err := p.admit(); err != nil {
			t.Fatalf("lần %d phải qua, nhận %d %v", i, code, err)
		}
	}
	if code, _ := p.admit(); code != 429 {
		t.Fatalf("lần 3 phải bị 429, nhận %d", code)
	}
	p.hits = nil
	p.trip("test")
	if code, _ := p.admit(); code != 409 {
		t.Fatalf("cầu dao nhảy phải 409, nhận %d", code)
	}
	p.reset()
	if code, err := p.admit(); err != nil {
		t.Fatalf("sau reset phải qua, nhận %d %v", code, err)
	}
}

func TestToInt(t *testing.T) {
	if toInt(200) != 200 || toInt(float64(403)) != 403 || toInt("x") != 0 {
		t.Fatal("toInt sai")
	}
}
