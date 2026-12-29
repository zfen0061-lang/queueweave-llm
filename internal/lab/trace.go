package lab

import (
	"cmp"
	"fmt"
	"math/rand"
	"slices"

	"queueweave/internal/arrival"
	"queueweave/internal/sim"
)

// Generate builds a workload without prompt text. All service times are simulated.
// The public Azure sample has fixed arrivals and ignores the random seed.
func Generate(scenario string, seed int) ([]sim.Request, error) {
	switch scenario {
	case "azure":
		return arrival.Build("tenant")
	case "azure-pooled":
		return arrival.Build("pooled")
	case "azure-oracle":
		return arrival.Build("oracle")
	case "azure-later":
		return arrival.Later()
	}
	rng := rand.New(rand.NewSource(int64(seed)))
	var rows []sim.Request
	count := map[string]int{}
	add := func(tenant string, t, duration, deadline int) {
		count[tenant]++
		prefix := map[string]string{"batch": "B", "chat": "C", "search": "S"}[tenant]
		first := min(duration, 10+rng.Intn(19)+duration/14)
		cost := max(1, (duration+rng.Intn(13)-6)/10)
		rows = append(rows, sim.Request{
			ID: fmt.Sprintf("%s-%03d", prefix, count[tenant]), Tenant: tenant, AtMS: t, ServiceMS: duration,
			FirstMS: first, Cost: cost, DeadlineMS: deadline,
		})
	}
	switch scenario {
	case "burst":
		for i := 0; i < 13; i++ {
			add("batch", i*6, 330+rng.Intn(182), 0)
		}
		for i := 0; i < 44; i++ {
			add("chat", 100+i*52+rng.Intn(21), 45+rng.Intn(45), 0)
		}
		for i := 0; i < 21; i++ {
			add("search", 116+i*112+rng.Intn(40), 96+rng.Intn(74), 0)
		}
		for i := 0; i < 5; i++ {
			add("batch", 690+i*340+rng.Intn(48), 340+rng.Intn(132), 0)
		}
	case "steady":
		for i := 0; i < 110; i++ {
			switch i % 10 {
			case 0:
				add("batch", i*39, 275+rng.Intn(171), 0)
			case 1, 4, 7:
				add("search", i*39+rng.Intn(22), 88+rng.Intn(78), 0)
			default:
				add("chat", i*39+rng.Intn(24), 42+rng.Intn(42), 0)
			}
		}
	case "deadline":
		for i := 0; i < 3; i++ {
			t := i * 1000
			for j := 0; j < 7; j++ {
				add("batch", t+9*j, 300+rng.Intn(125), 1200)
			}
			for j := 0; j < 23; j++ {
				add("chat", t+72+j*33+rng.Intn(16), 40+rng.Intn(40), 380)
			}
			for j := 0; j < 8; j++ {
				add("search", t+80+j*78+rng.Intn(31), 92+rng.Intn(86), 690)
			}
		}
	case "skew":
		for i := 0; i < 16; i++ {
			t := i * 153
			add("batch", t, 310+rng.Intn(101), 0)
			rows[len(rows)-1].Cost = 2 // deliberately underestimate the expensive tenant
			for j := 0; j < 3; j++ {
				add("chat", t+j*34+rng.Intn(18), 42+rng.Intn(49), 0)
			}
			for j := 0; j < 2; j++ {
				add("search", t+16+j*72+rng.Intn(29), 97+rng.Intn(91), 0)
			}
		}
	default:
		return nil, fmt.Errorf("unknown scenario %q", scenario)
	}
	slices.SortStableFunc(rows, func(a, b sim.Request) int { return cmp.Compare(a.AtMS, b.AtMS) })
	return rows, nil
}
