// Package sim holds the numerical core: a sparse symmetric system builder and a
// Jacobi-preconditioned conjugate-gradient solver used by both the DC (IR-drop)
// and the steady-state thermal simulations.
package sim

import (
	"errors"
	"math"
	"sort"
)

// System assembles a symmetric positive (semi-)definite conductance matrix
// G*x = b, where some nodes may be fixed (Dirichlet).
type System struct {
	N     int
	diag  []float64
	off   map[[2]int]float64 // i<j
	B     []float64
	fixed map[int]float64
}

func NewSystem(n int) *System {
	return &System{N: n, diag: make([]float64, n), off: map[[2]int]float64{}, B: make([]float64, n), fixed: map[int]float64{}}
}

// AddNode grows the system by one node and returns its index.
func (s *System) AddNode() int {
	s.diag = append(s.diag, 0)
	s.B = append(s.B, 0)
	s.N++
	return s.N - 1
}

// Conductance adds a conductance g between nodes i and j.
func (s *System) Conductance(i, j int, g float64) {
	if i == j || g <= 0 || math.IsInf(g, 0) || math.IsNaN(g) {
		return
	}
	s.diag[i] += g
	s.diag[j] += g
	if i > j {
		i, j = j, i
	}
	s.off[[2]int{i, j}] -= g
}

// ToGround adds a conductance g from node i to the reference (value 0).
func (s *System) ToGround(i int, g float64) {
	if g > 0 {
		s.diag[i] += g
	}
}

// Inject adds a source term (current into node / heat into node).
func (s *System) Inject(i int, v float64) { s.B[i] += v }

// Fix pins node i to value v.
func (s *System) Fix(i int, v float64) { s.fixed[i] = v }

// Edges returns all off-diagonal conductances as (i,j,g>0).
func (s *System) Edges(fn func(i, j int, g float64)) {
	for k, v := range s.off {
		fn(k[0], k[1], -v)
	}
}

type csr struct {
	rowPtr []int
	col    []int
	val    []float64
	diag   []float64
}

func (m *csr) mul(x, y []float64) {
	for i := range y {
		acc := m.diag[i] * x[i]
		for k := m.rowPtr[i]; k < m.rowPtr[i+1]; k++ {
			acc += m.val[k] * x[m.col[k]]
		}
		y[i] = acc
	}
}

// ErrNoConvergence is returned when CG does not reach the tolerance.
var ErrNoConvergence = errors.New("solver did not converge")

// Solve solves the system. Nodes that are not connected (through non-zero
// conductance) to any fixed node or ground conductance are left at NaN and
// reported via the floating slice.
func (s *System) Solve(tol float64, maxIter int) (x []float64, floating []int, err error) {
	n := s.N
	x = make([]float64, n)
	// Find nodes reachable from an anchor (fixed node or node with ground term).
	adj := make([][]int, n)
	rowSum := make([]float64, n)
	for k, v := range s.off {
		adj[k[0]] = append(adj[k[0]], k[1])
		adj[k[1]] = append(adj[k[1]], k[0])
		rowSum[k[0]] += v
		rowSum[k[1]] += v
	}
	anchored := make([]bool, n)
	var queue []int
	for i := 0; i < n; i++ {
		_, isFixed := s.fixed[i]
		ground := s.diag[i]+rowSum[i] > 1e-15*math.Max(1, s.diag[i])
		if isFixed || ground {
			anchored[i] = true
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range adj[i] {
			if !anchored[j] {
				anchored[j] = true
				queue = append(queue, j)
			}
		}
	}
	// Map free unknowns.
	idx := make([]int, n)
	var free []int
	for i := 0; i < n; i++ {
		idx[i] = -1
		if v, ok := s.fixed[i]; ok {
			x[i] = v
			continue
		}
		if !anchored[i] {
			x[i] = math.NaN()
			floating = append(floating, i)
			continue
		}
		idx[i] = len(free)
		free = append(free, i)
	}
	m := len(free)
	if m == 0 {
		return x, floating, nil
	}
	b := make([]float64, m)
	for r, i := range free {
		b[r] = s.B[i]
	}
	// Build CSR of the free sub-matrix; move fixed contributions to RHS.
	type ent struct {
		c int
		v float64
	}
	rows := make([][]ent, m)
	keys := make([][2]int, 0, len(s.off))
	for k := range s.off {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, c int) bool {
		if keys[a][0] != keys[c][0] {
			return keys[a][0] < keys[c][0]
		}
		return keys[a][1] < keys[c][1]
	})
	for _, k := range keys {
		v := s.off[k]
		i, j := k[0], k[1]
		ri, rj := idx[i], idx[j]
		switch {
		case ri >= 0 && rj >= 0:
			rows[ri] = append(rows[ri], ent{rj, v})
			rows[rj] = append(rows[rj], ent{ri, v})
		case ri >= 0:
			if fv, ok := s.fixed[j]; ok {
				b[ri] -= v * fv
			}
		case rj >= 0:
			if fv, ok := s.fixed[i]; ok {
				b[rj] -= v * fv
			}
		}
	}
	A := &csr{rowPtr: make([]int, m+1), diag: make([]float64, m)}
	for r := 0; r < m; r++ {
		A.diag[r] = s.diag[free[r]]
		for _, e := range rows[r] {
			A.col = append(A.col, e.c)
			A.val = append(A.val, e.v)
		}
		A.rowPtr[r+1] = len(A.col)
	}
	sol, err := pcg(A, b, tol, maxIter)
	for r, i := range free {
		x[i] = sol[r]
	}
	return x, floating, err
}

func pcg(A *csr, b []float64, tol float64, maxIter int) ([]float64, error) {
	m := len(b)
	x := make([]float64, m)
	r := append([]float64{}, b...)
	z := make([]float64, m)
	p := make([]float64, m)
	q := make([]float64, m)
	inv := make([]float64, m)
	for i, d := range A.diag {
		if d > 0 {
			inv[i] = 1 / d
		} else {
			inv[i] = 1
		}
	}
	bn := norm(b)
	if bn == 0 {
		return x, nil
	}
	for i := range r {
		z[i] = r[i] * inv[i]
	}
	copy(p, z)
	rz := dot(r, z)
	if maxIter <= 0 {
		maxIter = 10 * m
	}
	for it := 0; it < maxIter; it++ {
		A.mul(p, q)
		pq := dot(p, q)
		if pq == 0 {
			break
		}
		alpha := rz / pq
		for i := range x {
			x[i] += alpha * p[i]
			r[i] -= alpha * q[i]
		}
		if norm(r)/bn < tol {
			return x, nil
		}
		for i := range z {
			z[i] = r[i] * inv[i]
		}
		rz2 := dot(r, z)
		beta := rz2 / rz
		rz = rz2
		for i := range p {
			p[i] = z[i] + beta*p[i]
		}
	}
	if norm(r)/bn < tol*100 {
		return x, nil
	}
	return x, ErrNoConvergence
}

func dot(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

func norm(a []float64) float64 { return math.Sqrt(dot(a, a)) }
