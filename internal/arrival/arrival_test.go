package arrival

import (
	"slices"
	"strings"
	"testing"

	"queueweave/internal/sim"
)

func TestRecordedWindows(t *testing.T) {
	var reference []sim.Request
	for _, mode := range []string{"tenant", "pooled", "oracle"} {
		rows, err := Build(mode)
		if err != nil || len(rows) != 3784 {
			t.Fatalf("%s: %d requests, %v", mode, len(rows), err)
		}
		again, err := Build(mode)
		if err != nil || !slices.Equal(rows, again) {
			t.Fatalf("%s replay changed", mode)
		}
		if reference == nil {
			reference = rows
		}
		count := map[string]int{}
		for i, r := range rows {
			count[r.Tenant]++
			if r.AtMS < 0 || r.AtMS >= 480000 || (i > 0 && rows[i-1].AtMS > r.AtMS) || r.DeadlineMS != 0 {
				t.Fatalf("invalid timing for %+v", r)
			}
			// Independently tabulated calibration medians: 62 code rows,
			// 619 chat rows and 681 rows when the tenants are pooled.
			estimated := 13
			if r.Tenant == "chat" {
				estimated = 217
			}
			if mode == "pooled" {
				estimated = 183
			}
			work := r.FirstMS - 8 + 8*estimated
			if mode == "oracle" {
				work = r.ServiceMS
			}
			if r.Cost != (work+9)/10 {
				t.Fatalf("%s: wrong estimate for %+v", mode, r)
			}
			r.Cost = reference[i].Cost
			if r != reference[i] {
				t.Fatalf("%s changed more than cost at row %d", mode, i)
			}
		}
		if count["code"] != 1419 || count["chat"] != 2365 {
			t.Fatalf("%s got counts %v", mode, count)
		}
	}
	want := []sim.Request{
		{ID: "C-0001", Tenant: "chat", AtMS: 145, FirstMS: 84, ServiceMS: 620, Cost: 182},
		{ID: "K-0001", Tenant: "code", AtMS: 63041, FirstMS: 62, ServiceMS: 174, Cost: 16},
		{ID: "K-1419", Tenant: "code", AtMS: 465883, FirstMS: 27, ServiceMS: 675, Cost: 13},
		{ID: "C-2365", Tenant: "chat", AtMS: 479782, FirstMS: 38, ServiceMS: 3198, Cost: 177},
	}
	for _, r := range want {
		if !slices.Contains(reference, r) {
			t.Errorf("missing boundary record %+v", r)
		}
	}
}

const header = "TIMESTAMP,ContextTokens,GeneratedTokens\n"

func TestLaterWindow(t *testing.T) {
	rows, err := Later()
	if err != nil || len(rows) != 3921 {
		t.Fatalf("later window: %d requests, %v", len(rows), err)
	}
	seen := map[string]int{}
	times := map[string]int{"C-0001": 362, "K-0001": 2256, "K-1435": 479338, "C-2486": 479975}
	for i, r := range rows {
		seen[r.Tenant]++
		if r.AtMS < 0 || r.AtMS >= 480000 || i > 0 && r.AtMS < rows[i-1].AtMS {
			t.Fatalf("out of order at %s", r.ID)
		}
		if at, ok := times[r.ID]; ok && r.AtMS == at {
			delete(times, r.ID)
		}
		estimate := 13
		if r.Tenant == "chat" {
			estimate = 217
		}
		if r.DeadlineMS != 0 || r.Cost != (r.FirstMS-8+8*estimate+9)/10 {
			t.Fatalf("changed calibration at %s", r.ID)
		}
	}
	if len(times) > 0 || seen["code"] != 1435 || seen["chat"] != 2486 {
		t.Fatalf("boundary mismatches %v, counts %v", times, seen)
	}
}

func TestLaterCannotRefitOnSelectionOrValidation(t *testing.T) {
	initial := capture{header + `2023-11-16 18:17:04,1,3
2023-11-16 18:19:04,1,900
2023-11-16 18:27:03.9999999,1,900
`, header}
	later := capture{header + `2023-11-16 18:17:05,1,900
2023-11-16 18:27:03.9999999,1,900
2023-11-16 18:27:04,1,20
2023-11-16 18:35:03.9999999,1,30
2023-11-16 18:35:04,1,40
`, header}
	got, err := window("tenant", initial, &later)
	want := []sim.Request{
		{ID: "K-0001", Tenant: "code", AtMS: 0, FirstMS: 21, ServiceMS: 173, Cost: 4},
		{ID: "K-0002", Tenant: "code", AtMS: 479999, FirstMS: 21, ServiceMS: 253, Cost: 4},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("later requests %+v, err %v", got, err)
	}
	if _, err := window("tenant", capture{header, header}, &later); err == nil {
		t.Fatal("used a later file to supply missing training data")
	}
}

func TestCutoffsAndSubmillisecondOrder(t *testing.T) {
	code := header + `2023-11-16 18:17:03.9999999,1,99
2023-11-16 18:17:04,1,3
2023-11-16 18:19:03.9999999,1,9
2023-11-16 18:19:04.0009000,65,20
2023-11-16 18:19:04.0002000,64,10
2023-11-16 18:27:04,1,25
`
	conv := header + `2023-11-16 18:17:04,1,4
2023-11-16 18:19:03,1,5
2023-11-16 18:19:04,1,25
2023-11-16 18:19:04.0002000,1,30
2023-11-16 18:27:03.9999999,1,35
`
	want := []sim.Request{
		{ID: "C-0001", Tenant: "chat", AtMS: 0, FirstMS: 21, ServiceMS: 213, Cost: 5},
		{ID: "K-0001", Tenant: "code", AtMS: 0, FirstMS: 21, ServiceMS: 93, Cost: 4},
		{ID: "C-0002", Tenant: "chat", AtMS: 0, FirstMS: 21, ServiceMS: 253, Cost: 5},
		{ID: "K-0002", Tenant: "code", AtMS: 0, FirstMS: 22, ServiceMS: 174, Cost: 4},
		{ID: "C-0003", Tenant: "chat", AtMS: 479999, FirstMS: 21, ServiceMS: 293, Cost: 5},
	}
	got, err := build("tenant", code, conv)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestEvaluationOutputsCannotTrainEstimator(t *testing.T) {
	source := header + "2023-11-16 18:17:04,1,10\n2023-11-16 18:19:04,1,1\n2023-11-16 18:19:05,1,1\n"
	changed := strings.ReplaceAll(source, ",1,1\n", ",1,99\n")
	for _, mode := range []string{"tenant", "pooled", "oracle"} {
		a, err := build(mode, source, header)
		if err != nil {
			t.Fatal(err)
		}
		b, err := build(mode, changed, header)
		if err != nil {
			t.Fatal(err)
		}
		for i := range a {
			if a[i].ServiceMS == b[i].ServiceMS || (a[i].Cost != b[i].Cost) != (mode == "oracle") {
				t.Fatalf("%s output change: %+v vs %+v", mode, a[i], b[i])
			}
		}
	}
}

func TestInvalidInput(t *testing.T) {
	if rows, err := Build("unknown"); err == nil || rows != nil {
		t.Fatal("accepted unknown estimator")
	}
	valid := header + "2023-11-16 18:17:04,1,10\n2023-11-16 18:19:04,1,1\n"
	for _, data := range []string{
		"", header, "wrong,field,names\n", header + "2023-11-16 18:19:04,1,1\n",
		valid + "bad,1,2", valid + "2023-11-16 18:19:05,3",
		valid + "2023-11-16 18:19:05,-1,2", valid + "2023-11-16 18:19:05,1,0",
		valid + "2023-11-16 18:19:05,abc,2", valid + "2023-11-16 18:19:05,1,2147483647",
	} {
		if rows, err := build("tenant", data, header); err == nil || rows != nil {
			t.Errorf("accepted %q", data)
		}
	}
}
