package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

// Reglas congeladas el 2026-12-28. No cambiar hasta la revision del 2027-06-28.
const (
	costo   = 0.0015 // por operacion: comision + deslizamiento supuestos
	capital = 100.0
	maxPeso = 0.15
	stopPct = 0.20
	piso    = 70.0
	minimo  = 5.0
	banda   = 0.20
	nMon    = 3
	volObj  = 0.40
	minSen  = 3
	diasBTC = 250
	diasMon = 130
)

var canales = []int{10, 20, 30, 60, 90, 150, 250}

//go:embed modelo.json
var modeloJSON []byte

var modelo struct {
	Senales []string  `json:"senales"`
	Pesos   []float64 `json:"pesos"`
}

func init() {
	if err := json.Unmarshal(modeloJSON, &modelo); err != nil || len(modelo.Senales) != len(modelo.Pesos) {
		panic("modelo.json invalido")
	}
}

type Serie struct{ C, V []float64 } // cierre y volumen en USD, del mas viejo al mas nuevo

func extremos(w []float64) (lo, hi float64) {
	lo, hi = w[0], w[0]
	for _, x := range w {
		lo, hi = math.Min(lo, x), math.Max(hi, x)
	}
	return
}

// Senales: canales Donchian de BTC. Se prenden con un cierre maximo y se apagan bajo un stop que solo sube.
func Senales(c []float64) (out []bool, n int) {
	for _, L := range canales {
		on, s := false, 0.0
		for t := L - 1; t < len(c); t++ {
			lo, hi := extremos(c[t-L+1 : t+1])
			m := (hi + lo) / 2
			switch {
			case on && c[t] <= s:
				on = false
			case on:
				s = math.Max(s, m)
			case c[t] >= hi:
				on, s = true, m
			}
		}
		out = append(out, on)
		if on {
			n++
		}
	}
	return
}

func media(x []float64) float64 {
	s := 0.0
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}
func desvio(x []float64) float64 {
	m, s := media(x), 0.0
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return math.Sqrt(s / float64(len(x)-1))
}
func retornos(c []float64) []float64 {
	r := make([]float64, len(c)-1)
	for i := range r {
		r[i] = c[i+1]/c[i] - 1
	}
	return r
}
func ult(x []float64, n int) []float64 { return x[len(x)-n:] }
func fin(x []float64) float64          { return x[len(x)-1] }

type puesto struct {
	s    string
	p, v float64
}

func elegir(ps []puesto, f float64) map[string]float64 {
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].p != ps[j].p {
			return ps[i].p > ps[j].p
		}
		return ps[i].s < ps[j].s
	})
	w := map[string]float64{}
	for i, x := range ps {
		if i < nMon && x.p > 0 {
			w[x.s] = f * math.Min(maxPeso, volObj/x.v/nMon)
		}
	}
	return w
}

// PesosRegla: estrategia 1, momentum a 14/30/60/90 dias corregido por volatilidad.
func PesosRegla(m map[string]Serie, f float64) map[string]float64 {
	var ps []puesto
	for s, x := range m {
		v := desvio(ult(retornos(x.C), 60)) * math.Sqrt(365)
		if v <= 0 {
			continue
		}
		p := 0.0
		for _, L := range []int{14, 30, 60, 90} {
			p += (fin(x.C)/x.C[len(x.C)-1-L] - 1) / (v * math.Sqrt(float64(L)/365)) / 4
		}
		ps = append(ps, puesto{s, p, v})
	}
	return elegir(ps, f)
}

func emaA(x []float64, a float64) []float64 {
	o := make([]float64, len(x))
	o[0] = x[0]
	for i := 1; i < len(x); i++ {
		o[i] = a*x[i] + (1-a)*o[i-1]
	}
	return o
}
func ema(x []float64, n int) []float64 { return emaA(x, 2/float64(n+1)) }

func indicadores(x Serie) map[string]float64 {
	c, v, r := x.C, x.V, retornos(x.C)
	p, o := fin(c), map[string]float64{}
	up, dn := make([]float64, len(r)), make([]float64, len(r))
	for i := range r {
		d := c[i+1] - c[i]
		up[i], dn[i] = math.Max(d, 0), math.Max(-d, 0)
	}
	for _, n := range []int{7, 14, 28} {
		u, d := fin(emaA(up, 1/float64(n))), fin(emaA(dn, 1/float64(n)))
		o[fmt.Sprintf("rsi%d", n)] = 100 - 100/(1+u/d)
	}
	for _, n := range []int{5, 10, 20, 50, 100} {
		o[fmt.Sprintf("precio/ema%d", n)] = p/fin(ema(c, n)) - 1
	}
	for _, q := range [][2]int{{9, 21}, {20, 50}} {
		o[fmt.Sprintf("ema%d/%d", q[0], q[1])] = fin(ema(c, q[0]))/fin(ema(c, q[1])) - 1
	}
	a, b := ema(c, 12), ema(c, 26)
	mc := make([]float64, 0, len(c))
	for i := 25; i < len(c); i++ { // igual que en el entrenamiento: existe desde el dia 26
		mc = append(mc, (a[i]-b[i])/c[i])
	}
	o["macd"], o["macd_hist"] = fin(mc), fin(mc)-fin(ema(mc, 9))
	for _, n := range []int{14, 28} {
		lo, hi := extremos(ult(c, n))
		o[fmt.Sprintf("estoc%d", n)] = (p - lo) / (hi - lo)
	}
	s := desvio(ult(c, 20))
	o["boll"], o["boll_ancho"] = (p-media(ult(c, 20)))/s, s/p
	for _, n := range []int{7, 14, 30, 60, 90} {
		o[fmt.Sprintf("mom%d", n)] = p/c[len(c)-1-n] - 1
	}
	for _, q := range [][2]int{{3, 20}, {7, 30}, {20, 90}} {
		o[fmt.Sprintf("vol%d/%d", q[0], q[1])] = media(ult(v, q[0]))/media(ult(v, q[1])) - 1
	}
	vr := 0.0
	for i := len(c) - 7; i < len(c); i++ {
		vr += (c[i]/c[i-1] - 1) * v[i] / media(v[i-29:i+1]) / 7
	}
	_, mx := extremos(ult(c, 90))
	o["vol_x_ret"], o["volat"], o["dist_max90"] = vr, desvio(ult(r, 60)), p/mx-1
	return o
}

// Puntajes: estrategia 2. Ordena cada indicador entre las monedas y suma con los pesos aprendidos.
func Puntajes(m map[string]Serie) map[string]float64 {
	in, out := map[string]map[string]float64{}, map[string]float64{}
	for s, x := range m {
		in[s] = indicadores(x)
	}
	for k, nom := range modelo.Senales {
		n := 0.0
		for _, x := range in {
			if v, ok := x[nom]; !ok {
				panic("falta indicador " + nom)
			} else if !math.IsNaN(v) {
				n++
			}
		}
		for s, x := range in {
			if math.IsNaN(x[nom]) {
				continue
			}
			men, ig := 0.0, 0.0
			for _, y := range in {
				if y[nom] < x[nom] {
					men++
				} else if y[nom] == x[nom] {
					ig++
				}
			}
			out[s] += modelo.Pesos[k] * ((men+(ig+1)/2)/n - 0.5)
		}
	}
	return out
}

func PesosModelo(m map[string]Serie, f float64) map[string]float64 {
	var ps []puesto
	for s, p := range Puntajes(m) {
		ps = append(ps, puesto{s, p, desvio(ult(retornos(m[s].C), 60)) * math.Sqrt(365)})
	}
	return elegir(ps, f)
}

// ---- cuenta ficticia ----

type Pos struct{ Cant, Entrada float64 }
type Cuenta struct {
	Efectivo  float64
	Pos       map[string]Pos
	Objetivo  map[string]float64 `json:",omitempty"` // solo la usa el modelo, que decide los domingos
	StopDia   map[string]string  `json:",omitempty"` // dia UTC en que cada moneda salio por stop
	Terminada bool
}

func Nueva() *Cuenta {
	return &Cuenta{Efectivo: capital, Pos: map[string]Pos{}, Objetivo: map[string]float64{}, StopDia: map[string]string{}}
}
func (a *Cuenta) Valor(p map[string]float64) float64 {
	v := a.Efectivo
	for s, x := range a.Pos {
		v += x.Cant * p[s]
	}
	return v
}
func (a *Cuenta) vender(s string, px, usd float64) {
	x := a.Pos[s]
	if usd <= 0 || usd >= x.Cant*px {
		a.Efectivo += x.Cant * px * (1 - costo)
		delete(a.Pos, s)
		return
	}
	a.Efectivo += usd * (1 - costo)
	x.Cant -= usd / px
	a.Pos[s] = x
}
func (a *Cuenta) comprar(s string, px, usd float64) {
	x, n := a.Pos[s], usd/px
	a.Pos[s] = Pos{x.Cant + n, (x.Entrada*x.Cant + usd) / (x.Cant + n)}
	a.Efectivo -= usd * (1 + costo)
}
func claves[T any](m map[string]T) []string {
	k := make([]string, 0, len(m))
	for s := range m {
		k = append(k, s)
	}
	sort.Strings(k)
	return k
}

type Accion struct {
	Que, Moneda string
	Precio, USD float64
}

// Stops vende lo que este 20% o mas bajo la entrada y aplica el piso de la cuenta.
func (a *Cuenta) Stops(p map[string]float64, dia string) (ac []Accion) {
	for _, s := range claves(a.Pos) {
		if x := a.Pos[s]; p[s] <= x.Entrada*(1-stopPct) {
			ac = append(ac, Accion{"STOP", s, p[s], x.Cant * p[s]})
			a.vender(s, p[s], 0)
			a.StopDia[s] = dia
			delete(a.Objetivo, s)
		}
	}
	if a.Valor(p) <= piso && !a.Terminada {
		a.Terminada = true
		for _, s := range claves(a.Pos) {
			ac = append(ac, Accion{"CIERRE FINAL", s, p[s], a.Pos[s].Cant * p[s]})
			a.vender(s, p[s], 0)
		}
	}
	return
}

// Ajustar lleva la cuenta a los pesos w: primero vende, despues compra.
func (a *Cuenta) Ajustar(w, p map[string]float64, dia string) (ac []Accion) {
	if a.Terminada {
		return
	}
	obj := map[string]float64{}
	for s, x := range w {
		if a.StopDia[s] != dia {
			obj[s] = x
		}
	}
	V := a.Valor(p)
	for _, s := range claves(a.Pos) {
		h := a.Pos[s].Cant * p[s]
		if t, ok := obj[s]; !ok {
			ac = append(ac, Accion{"VENDE", s, p[s], h})
			a.vender(s, p[s], 0)
		} else if d := h - t*V; d >= minimo && d > banda*h {
			ac = append(ac, Accion{"REDUCE", s, p[s], d})
			a.vender(s, p[s], d)
		}
	}
	for _, s := range claves(obj) {
		h := a.Pos[s].Cant * p[s]
		if d := obj[s]*V - h; d >= minimo && d > banda*obj[s]*V {
			q := "COMPRA"
			if h > 0 {
				q = "AUMENTA"
			}
			ac = append(ac, Accion{q, s, p[s], d})
			a.comprar(s, p[s], d)
		}
	}
	return
}
