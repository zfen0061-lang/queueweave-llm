package lab

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"queueweave/internal/sim"
)

const csvHeader = "tenant,arrival_ms,start_ms,first_output_ms,end_ms"

func TestCSVHandTraceMatchesEveryPolicy(t *testing.T) {
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile("../../examples/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	got, err := ParseCSV(read("timings.csv"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := Parse(read("hand-trace.json"))
	if err != nil {
		t.Fatal(err)
	}

	// Change only the old fixture's labels. In particular, request 2
	// waited 17 ms before starting. Its service must remain 180 ms.
	aliases := map[string]string{"batch": "tenant-1", "chat": "tenant-2", "search": "tenant-3"}
	for i := range want.Trace {
		want.Trace[i].Tenant = aliases[want.Trace[i].Tenant]
		want.Trace[i].ID = fmt.Sprintf("req-%d", i+1)
	}
	if !slices.Equal(got.Trace, want.Trace) {
		t.Fatalf("CSV trace differs from JSON:\n%v\n%v", got.Trace, want.Trace)
	}
	got.Workers, got.Queue, got.Quantum, got.TargetMS = want.Workers, want.Queue, want.Quantum, want.TargetMS
	a, err := Compare(got)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Compare(want)
	if err != nil {
		t.Fatal(err)
	}
	if a.Digest != b.Digest || len(a.Runs) != 3 || len(b.Runs) != 3 {
		t.Fatal("expected matching trace identity and all three policies")
	}
	for i, run := range a.Runs {
		if !reflect.DeepEqual(run, b.Runs[i]) {
			t.Fatalf("%s: per-request records or metrics differ", run.Policy)
		}
	}
}

func TestCSVReorderedPrivateInput(t *testing.T) {
	src := []byte("\ufefffirst_output_ms,tenant,arrival_ms,start_ms,end_ms,id,PRIVATE_HEADER\r\n" +
		"109,\"PRIVATE,甲\",105,108,110,PRIVATE_ID,\"PRIVATE_PROMPT\r\nmore\"\r\n" +
		"103,PRIVATE_B,100,102,103,PRIVATE_ID,x\r\n" +
		"106,\"PRIVATE,甲\",105,105,107,PRIVATE_ID,y\r\n")
	original := bytes.Clone(src)
	got, err := ParseCSV(src)
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Scenario = "custom"
	want.Trace = []sim.Request{
		{ID: "req-1", Tenant: "tenant-1", AtMS: 5, Cost: 1, FirstMS: 1, ServiceMS: 2},
		{ID: "req-2", Tenant: "tenant-2", AtMS: 0, Cost: 1, FirstMS: 1, ServiceMS: 1},
		{ID: "req-3", Tenant: "tenant-1", AtMS: 5, Cost: 1, FirstMS: 1, ServiceMS: 2},
	}
	if !reflect.DeepEqual(got, want) || !bytes.Equal(src, original) {
		t.Fatal("unexpected defaults, aliases, request order, origin or input mutation")
	}
	out, err := Compare(got)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(out)
	if err != nil || bytes.Contains(wire, []byte("PRIVATE")) {
		t.Fatal("report retained original labels or unrelated fields")
	}
	for _, run := range out.Runs {
		if run.Records[0].Worker != 0 || run.Records[2].Worker != 1 {
			t.Errorf("%s: equal arrivals did not preserve CSV order", run.Policy)
		}
	}
}

func TestCSVInvalidRowsDoNotLeakData(t *testing.T) {
	const good = "PRIVATE_TENANT,5,10,12,14"
	for _, tc := range []struct {
		src  string
		line int
		want string
	}{
		{"", 1, "tenant"},
		{csvHeader, 1, "at least one"},
		{strings.Replace(csvHeader, "tenant", "PRIVATE_HEADER", 1), 1, "tenant"},
		{strings.Replace(csvHeader, "arrival_ms", "Arrival_ms", 1), 1, "arrival_ms"},
		{csvHeader + ",tenant", 1, "duplicate tenant"},
		{csvHeader + ",cost,cost", 1, "duplicate cost"},
		{csvHeader + ",status,status", 1, "duplicate status"},
		{csvHeader + "\nPRIVATE_ID,1", 2, "column count"},
		{csvHeader + "\n\"PRIVATE_FIELD,5,10,12,14", 2, "quoting"},
		{csvHeader + "\n   ,1,2,3,4", 2, "tenant"},
		{csvHeader + "\nPRIVATE_TENANT,1,1,1,3", 2, "first_output_ms"},
		{csvHeader + "\nPRIVATE_TENANT,4,3,7,10", 2, "start_ms"},
		{csvHeader + "\nPRIVATE_TENANT,1,2,6,5", 2, "end_ms"},
		{csvHeader + "\nPRIVATE_TENANT,-1,2,3,4", 2, "arrival_ms"},
		{csvHeader + "\nPRIVATE_TENANT,1,2,3.5,4", 2, "first_output_ms"},
		{csvHeader + "\nPRIVATE_TENANT,1,2,3,9223372036854775808", 2, "end_ms"},
		{csvHeader + "\nPRIVATE_TENANT,1,2,3,86400003", 2, "end_ms"},
		{csvHeader + "\nPRIVATE_TENANT,86400001,86400001,86400002,86400002\nPRIVATE_B,0,2,3,4", 3, "arrival_ms"},
		{csvHeader + "\n" + good + "\nPRIVATE_TENANT,1,2,3,\xff", 3, "UTF-8"},
		{csvHeader + ",status\n" + good + ",timeout", 2, "status"},
		{csvHeader + ",status\n" + good + ",PRIVATE_VALUE", 2, "status"},
		{csvHeader + ",cost\n" + good + ",", 2, "cost"},
		{csvHeader + ",cost\n" + good + ",0", 2, "cost"},
		{csvHeader + ",cost\n" + good + ",4097", 2, "cost"},
		{csvHeader + ",deadline_ms\n" + good + ",", 2, "deadline_ms"},
		{csvHeader + ",deadline_ms\n" + good + ",86400001", 2, "deadline_ms"},
		{csvHeader + ",id\n" + good + ",\"PRIVATE_ID\nnext\"\nPRIVATE_TENANT,PRIVATE_NUMBER,2,3,4,id", 4, "arrival_ms"},
	} {
		got, err := ParseCSV([]byte(tc.src))
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("line %d:", tc.line)) ||
			!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "PRIVATE") || len(got.Trace) != 0 {
			t.Errorf("expected a private-safe error on line %d about %s, got %v", tc.line, tc.want, err)
		}
	}
}

func TestCSVMaxIntAndDuration(t *testing.T) {
	data := csvHeader + ",cost,deadline_ms\n" +
		"a,9223372036854775806,9223372036854775806,9223372036854775807,9223372036854775807,4096,86400000\n" +
		"b,9223372036768375806,9223372036768375806,9223372036854775806,9223372036854775806,1,0"
	c, err := ParseCSV([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	a, b := c.Trace[0], c.Trace[1]
	if a.AtMS != 86400000 || a.ServiceMS != 1 || a.Cost != 4096 || a.DeadlineMS != 86400000 ||
		b.AtMS != 0 || b.FirstMS != 86400000 || b.ServiceMS != 86400000 {
		t.Fatal("integer overflow at the supported boundaries")
	}
}

func TestCSVLimits(t *testing.T) {
	var rows strings.Builder
	rows.WriteString(csvHeader + "\n")
	for i := 0; i < 20_000; i++ {
		fmt.Fprintf(&rows, "tenant%d,0,1,2,3\n", i%64)
	}
	c, err := ParseCSV([]byte(rows.String()))
	if err != nil || len(c.Trace) != 20_000 || c.Trace[63].Tenant != "tenant-64" || c.Trace[19_999].ID != "req-20000" {
		t.Fatal("maximum legal size rejected", err)
	}
	if _, err := ParseCSV([]byte(rows.String() + "tenant1,0,1,2,3")); err == nil || !strings.Contains(err.Error(), "20000") {
		t.Fatal("expected request limit error", err)
	}
	small := strings.SplitN(rows.String(), "\n", 66)
	if _, err := ParseCSV([]byte(strings.Join(small[:65], "\n") + "\ntenant65,0,1,2,3")); err == nil || !strings.Contains(err.Error(), "64 distinct tenants") {
		t.Fatal("expected tenant limit error", err)
	}
	file := []byte(csvHeader + ",ignored\nteam,0,1,2,3,")
	file = append(file, bytes.Repeat([]byte{'a'}, MaxBytes-len(file))...)
	if _, err := ParseCSV(file); err != nil {
		t.Fatal("maximum file size rejected", err)
	}
	if _, err := ParseCSV(append(file, 'b')); err == nil || !strings.Contains(err.Error(), "6 MiB") {
		t.Fatal("expected file size limit error", err)
	}
}
