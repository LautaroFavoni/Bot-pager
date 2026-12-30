package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Cuentas intradia, en papel y separadas de las estrategias congeladas 1 y 2.
// En los backtests perdieron o rindieron menos que tener la moneda: estan para mirar y aprender.
const (
	costoFut    = 0.0007 // por lado: comision de futuros + deslizamiento
	costoGrid   = 0.001  // por lado: comision spot
	parte       = 0.25   // parte del saldo por posicion, sin apalancar
	maxAbiertas = 4
	pisoIntra   = 50.0
	pasoGrid    = 0.02
	nivelesGrid = 10
	velasMin    = 260
)

var monedasIntra = []string{"BTC", "ETH", "SOL", "LINK", "AVAX", "SUI"}
var nombresIntra = []string{"bollinger5", "vwap5", "ema5", "combo5", "ruptura15", "rsi1h", "grilla", "azar"}
var descIntra = map[string]string{
	"combo5":     "scalper 5 min: Bollinger, VWAP y tendencia de 200 horas, las tres a la vez",
	"bollinger5": "scalper 5 min: compra bajo la banda de Bollinger y sale en la del medio",
	"vwap5":      "scalper 5 min: precio muy lejos del VWAP del dia, apuesta a que vuelve",
	"ema5":       "scalper 5 min: retroceso a la EMA 21 a favor de la tendencia",
	"grilla":     "compra BTC cada 2% que baja y vende 2% arriba",
	"ruptura15":  "ruptura en 15 min con volumen, EMAs y VWAP",
	"rsi1h":      "retroceso con RSI de 2 velas a favor de la tendencia, 1 hora",
	"azar":       "entra al azar: si otra no le gana a esta, no sirve",
}

type Vela struct {
	T             int64 // apertura, ms
	O, H, L, C, V float64
}
type PosI struct {
	Lado          float64 // +1 compra, -1 venta en corto
	Entrada, USD  float64
	R             float64 // distancia del stop, en precio
	Obj           float64 `json:",omitempty"` // objetivo unico: cierra todo
	Stop, T1, T2  float64 // T1 y T2 en 0 si no se usan
	Mitad         bool    // ya se cerro media posicion
	Velas, Maximo int
	Desde         int64
	Neto          float64 // resultado acumulado de esta operacion
	// solo duo_re: precio y tamaño de la primera compra, movimiento diario normal y recompras ya intentadas
	Base, Unidad, Mov float64 `json:",omitempty"`
	Recompras         int     `json:",omitempty"`
}
type Lote struct{ Cant, Venta, Costo float64 }
type CuentaI struct {
	Saldo        float64 // realizado
	Pos          map[string]*PosI
	Lotes        map[string]Lote // grilla: por nivel
	Base, Unidad float64         `json:",omitempty"`
	Ops, Ganadas int
	Costos       float64
	Terminada    bool
}
type Op struct {
	T                   int64
	Cuenta, Moneda, Que string
	Precio, USD, Neto   float64
	Cierre              bool
}
type EstadoI struct {
	Inicio          int64
	Ultima          map[string]int64 // por moneda+marco, ultima vela procesada
	Precio          map[string]float64
	Cuentas         map[string]*CuentaI
	Ops             []Op // las ultimas 1000
	Avisos          string
	Media1h         map[string]float64 // media de 200 horas, para combo5
	MezclaBase      map[string]float64
	Tasa            *Tasa
	Ahorro          *Ahorro
	Horas           *Horarias `json:",omitempty"`
	aResumen, aviso string
	Resumen         int64 // hasta cuando se informo en el resumen
}

func nuevoI() *EstadoI {
	e := &EstadoI{Ultima: map[string]int64{}, Precio: map[string]float64{}, Cuentas: map[string]*CuentaI{}, Avisos: "resumen"}
	for _, n := range nombresIntra {
		e.Cuentas[n] = &CuentaI{Saldo: capital, Pos: map[string]*PosI{}, Lotes: map[string]Lote{}}
	}
	return e
}
func cargarI() (*EstadoI, error) {
	b, err := os.ReadFile(filepath.Join(dir(), "intradia.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nuevoI(), nil
	}
	if err != nil {
		return nil, err
	}
	e := nuevoI()
	if err := json.Unmarshal(b, e); err != nil {
		return nil, fmt.Errorf("intradia.json: %w", err)
	}
	for _, a := range e.Cuentas {
		if a.Pos == nil {
			a.Pos = map[string]*PosI{}
		}
		if a.Lotes == nil {
			a.Lotes = map[string]Lote{}
		}
	}
	return e, nil
}
func guardarI(e *EstadoI) error {
	if len(e.Ops) > 1000 {
		e.Ops = e.Ops[len(e.Ops)-1000:]
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f := filepath.Join(dir(), "intradia.json")
	if err := os.WriteFile(f+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}

// Valor real: incluye lo abierto al precio dado, tambien lo que va perdiendo.
func (a *CuentaI) Valor(p map[string]float64) float64 {
	v := a.Saldo
	for s, x := range a.Pos {
		v += x.Lado * (p[s]/x.Entrada - 1) * x.USD
	}
	for _, l := range a.Lotes {
		v += l.Cant * p["BTC"]
	}
	return v
}

func (e *EstadoI) anotar(o Op) { e.Ops = append(e.Ops, o) }

func (e *EstadoI) abrir(n, s string, t int64, lado, px, r float64, t1, t2 float64, maximo int) {
	a := e.Cuentas[n]
	if a.Terminada || a.Pos[s] != nil || len(a.Pos) >= maxAbiertas || r <= 0 {
		return
	}
	u := a.Valor(e.Precio) * parte
	c := u * costoFut
	a.Saldo -= c
	a.Costos += c
	x := &PosI{Lado: lado, Entrada: px, USD: u, R: r, Stop: px - lado*r, Maximo: maximo, Desde: t, Neto: -c}
	if t2 > 0 {
		x.T1, x.T2 = px+lado*t1*r, px+lado*t2*r
	}
	a.Pos[s] = x
	q := "COMPRA"
	if lado < 0 {
		q = "VENDE EN CORTO"
	}
	e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: q, Precio: px, USD: u})
}

func (e *EstadoI) cerrar(n, s string, t int64, px, frac float64, que string) {
	a := e.Cuentas[n]
	x := a.Pos[s]
	u := x.USD * frac
	g := x.Lado*(px/x.Entrada-1)*u - u*costoFut
	a.Saldo += g
	a.Costos += u * costoFut
	x.USD -= u
	x.Neto += g
	if frac < 1 {
		x.Mitad, x.Stop = true, x.Entrada
		e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: que, Precio: px, USD: u, Neto: g})
		return
	}
	a.Ops++
	if x.Neto > 0 {
		a.Ganadas++
	}
	delete(a.Pos, s)
	e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: que, Precio: px, USD: u, Neto: x.Neto, Cierre: true})
}

// manejar revisa stop, objetivos y vencimiento con una vela cerrada. Si toca stop y objetivo, cuenta el stop.
func (e *EstadoI) manejar(n, s string, v Vela) {
	x := e.Cuentas[n].Pos[s]
	if x == nil || v.T < x.Desde {
		return
	}
	x.Velas++
	toca := func(px float64, aFavor bool) bool {
		if (x.Lado > 0) == aFavor {
			return v.H >= px
		}
		return v.L <= px
	}
	switch {
	case toca(x.Stop, false):
		px := x.Stop
		if x.Lado > 0 { // si abrio mas alla del stop, sale al precio de apertura
			px = math.Min(px, v.O)
		} else {
			px = math.Max(px, v.O)
		}
		e.cerrar(n, s, v.T, px, 1, "STOP")
		return
	case x.Obj > 0 && toca(x.Obj, true):
		e.cerrar(n, s, v.T, x.Obj, 1, "OBJETIVO")
		return
	case x.T2 > 0 && !x.Mitad && toca(x.T1, true):
		e.cerrar(n, s, v.T, x.T1, .5, "MITAD")
		if toca(x.T2, true) {
			e.cerrar(n, s, v.T, x.T2, 1, "OBJETIVO")
			return
		}
	case x.T2 > 0 && x.Mitad && toca(x.T2, true):
		e.cerrar(n, s, v.T, x.T2, 1, "OBJETIVO")
		return
	}
	if x.Velas >= x.Maximo {
		e.cerrar(n, s, v.T, v.C, 1, "CIERRA POR TIEMPO")
	}
}

func (e *EstadoI) grilla(v Vela) {
	a := e.Cuentas["grilla"]
	if a.Terminada {
		return
	}
	if a.Base == 0 {
		a.Base, a.Unidad = v.C, a.Saldo/nivelesGrid
		return
	}
	vendido := map[string]bool{}
	for _, k := range claves(a.Lotes) {
		if l := a.Lotes[k]; v.H >= l.Venta {
			vendido[k] = true
			c := l.Cant * l.Venta * costoGrid
			g := l.Cant*l.Venta - c
			a.Saldo += g
			a.Costos += c
			a.Ops++
			a.Ganadas++
			delete(a.Lotes, k)
			e.anotar(Op{T: v.T, Cuenta: "grilla", Moneda: "BTC", Que: "VENDE", Precio: l.Venta, USD: g, Neto: g - l.Costo, Cierre: true})
		}
	}
	if len(a.Lotes) == 0 && v.C > a.Base*(1+pasoGrid) {
		a.Base, a.Unidad = v.C, a.Saldo/nivelesGrid
		return
	}
	for i := 1; i <= nivelesGrid; i++ {
		k := fmt.Sprintf("%02d", i)
		px := a.Base * math.Pow(1-pasoGrid, float64(i))
		if _, ya := a.Lotes[k]; !ya && !vendido[k] && v.L <= px && a.Saldo >= a.Unidad*.999 {
			c := a.Unidad * costoGrid
			a.Lotes[k] = Lote{(a.Unidad - c) / px, px * (1 + pasoGrid), a.Unidad}
			a.Saldo -= a.Unidad
			a.Costos += c
			e.anotar(Op{T: v.T, Cuenta: "grilla", Moneda: "BTC", Que: "COMPRA", Precio: px, USD: a.Unidad})
		}
	}
}

func cierres(v []Vela) []float64 {
	o := make([]float64, len(v))
	for i := range v {
		o[i] = v[i].C
	}
	return o
}
func atr(v []Vela, n int) float64 {
	s := 0.0
	for i := len(v) - n; i < len(v); i++ {
		c := v[i-1].C
		s += math.Max(v[i].H-v[i].L, math.Max(math.Abs(v[i].H-c), math.Abs(v[i].L-c)))
	}
	return s / float64(n)
}

// senalRuptura exige las 5 condiciones en la ultima vela de 15 min. Devuelve +1, -1 o 0.
func senalRuptura(v []Vela) float64 {
	u, c := v[len(v)-1], cierres(v)
	if u.H <= u.L || math.Abs(u.C-u.O)/(u.H-u.L) <= .6 {
		return 0
	}
	sv := 0.0
	for _, x := range v[len(v)-20:] {
		sv += x.V / 20
	}
	if u.V <= 1.5*sv {
		return 0
	}
	a, b, d := fin(ema(c, 9)), fin(ema(c, 21)), fin(ema(c, 50))
	dia, q, w := u.T-u.T%diaMs, 0.0, 0.0
	for _, x := range v {
		if x.T >= dia {
			q += x.V
			w += x.V / ((x.H + x.L + x.C) / 3)
		}
	}
	vw, hi, lo := q/w, 0.0, math.Inf(1)
	for _, x := range v[len(v)-21 : len(v)-1] {
		hi, lo = math.Max(hi, x.H), math.Min(lo, x.L)
	}
	switch {
	case u.C > u.O && a > b && b > d && u.C > vw && u.C > hi:
		return 1
	case u.C < u.O && a < b && b < d && u.C < vw && u.C < lo:
		return -1
	}
	return 0
}

func rsi(c []float64, n int) float64 {
	up, dn := make([]float64, len(c)-1), make([]float64, len(c)-1)
	for i := range up {
		d := c[i+1] - c[i]
		up[i], dn[i] = math.Max(d, 0), math.Max(-d, 0)
	}
	u, d := fin(emaA(up, 1/float64(n))), fin(emaA(dn, 1/float64(n)))
	if u+d == 0 {
		return 50
	}
	return 100 * u / (u + d)
}

var dado = rand.Float64

// paso15 y paso1h procesan la ultima vela de h, ya cerrada; las anteriores son contexto.
func (e *EstadoI) paso15(s string, h []Vela) {
	u := h[len(h)-1]
	e.Precio[s] = u.C
	if s == "BTC" {
		e.grilla(u)
	}
	e.manejar("ruptura15", s, u)
	if l := senalRuptura(h); l != 0 {
		e.abrir("ruptura15", s, u.T+15*60000, l, u.C, 1.5*atr(h, 14), 1.5, 3.7, 96)
	}
	e.piso(u.T)
}
func bandas(c []float64, n int) (med, sd float64) {
	x := ult(c, n)
	med = media(x)
	for _, y := range x {
		sd += (y - med) * (y - med) / float64(n)
	}
	return med, math.Sqrt(sd)
}

// vwapDia da el VWAP del dia UTC y su desvio; n es cuantas velas lleva el dia.
func vwapDia(v []Vela) (vw, sd float64, n int) {
	u := fin2(v)
	dia := u.T - u.T%diaMs
	q, b, b2 := 0.0, 0.0, 0.0
	for _, x := range v {
		if x.T >= dia && x.V > 0 {
			p := (x.H + x.L + x.C) / 3
			q += x.V
			b += x.V / p
			b2 += x.V * p
			n++
		}
	}
	if b == 0 {
		return u.C, 0, 0
	}
	vw = q / b
	return vw, math.Sqrt(math.Max(b2/b-vw*vw, 0)), n
}
func fin2(v []Vela) Vela { return v[len(v)-1] }

// paso5: los tres scalpers.
func (e *EstadoI) paso5(s string, h []Vela) {
	u, c := fin2(h), cierres(h)
	a := c[:len(c)-1]
	e.Precio[s] = u.C
	t, at := u.T+300000, atr(h, 14)

	// Bollinger 20,2 solo compra; sale al volver a la banda media. El stop de 2% es agregado.
	e.manejar("bollinger5", s, u)
	m, sd := bandas(c, 20)
	m0, sd0 := bandas(a, 20)
	if x := e.Cuentas["bollinger5"].Pos[s]; x != nil && u.T >= x.Desde && u.C > m {
		e.cerrar("bollinger5", s, t, u.C, 1, "SALE EN LA MEDIA")
	}
	if u.C < m-2*sd && fin(a) >= m0-2*sd0 {
		e.abrir("bollinger5", s, t, 1, u.C, .02*u.C, 0, 0, 288)
	}

	// Combinada: las dos senales de compra y a favor de la tendencia. Misma salida que Bollinger.
	vw, ds, n := vwapDia(h)
	e.manejar("combo5", s, u)
	if x := e.Cuentas["combo5"].Pos[s]; x != nil && u.T >= x.Desde && u.C > m {
		e.cerrar("combo5", s, t, u.C, 1, "SALE EN LA MEDIA")
	}
	if ten := e.Media1h[s]; ten > 0 && u.C > ten && u.C < m-2*sd && n >= 24 && ds > 0 && (u.C-vw)/ds < -2.5 {
		e.abrir("combo5", s, t, 1, u.C, .02*u.C, 0, 0, 288)
	}

	// VWAP: entra a mas de 2,5 desvios, sale en el VWAP, stop de 3 ATR, maximo 4 horas.
	e.manejar("vwap5", s, u)
	if x := e.Cuentas["vwap5"].Pos[s]; x != nil && u.T >= x.Desde && x.Lado*(u.C-vw) >= 0 {
		e.cerrar("vwap5", s, t, u.C, 1, "SALE EN EL VWAP")
	}
	if n >= 24 && ds > 0 {
		if z := (u.C - vw) / ds; z < -2.5 {
			e.abrir("vwap5", s, t, 1, u.C, 3*at, 0, 0, 48)
		} else if z > 2.5 {
			e.abrir("vwap5", s, t, -1, u.C, 3*at, 0, 0, 48)
		}
	}

	// EMAs 9/21/55 ordenadas, toca la de 21 y cierra otra vez del lado de la 9. Stop 1,5 ATR, objetivo 1,2 veces el stop.
	e.manejar("ema5", s, u)
	x, y, z := fin(ema(c, 9)), fin(ema(c, 21)), fin(ema(c, 55))
	if x > y && y > z && u.L <= y && u.C > x {
		e.abrir("ema5", s, t, 1, u.C, 1.5*at, 0, 0, 48)
	} else if x < y && y < z && u.H >= y && u.C < x {
		e.abrir("ema5", s, t, -1, u.C, 1.5*at, 0, 0, 48)
	}
	if p := e.Cuentas["ema5"].Pos[s]; p != nil && p.Desde == t {
		p.Obj = p.Entrada + p.Lado*1.2*p.R
	}
	e.piso(t)
}

func (e *EstadoI) paso1h(s string, h []Vela) {
	u, c := h[len(h)-1], cierres(h)
	e.Precio[s] = u.C
	e.manejar("rsi1h", s, u)
	e.manejar("azar", s, u)
	r, m, at := rsi(c, 2), media(ult(c, 200)), atr(h, 24)
	if e.Media1h == nil {
		e.Media1h = map[string]float64{}
	}
	e.Media1h[s] = m
	if x := e.Cuentas["rsi1h"].Pos[s]; x != nil && u.T >= x.Desde && ((x.Lado > 0 && r > 60) || (x.Lado < 0 && r < 40)) {
		e.cerrar("rsi1h", s, u.T, u.C, 1, "SALE POR RSI")
	}
	t := u.T + 3600000
	if r < 10 && u.C > m {
		e.abrir("rsi1h", s, t, 1, u.C, 3*at, 0, 0, 24)
	} else if r > 90 && u.C < m {
		e.abrir("rsi1h", s, t, -1, u.C, 3*at, 0, 0, 24)
	}
	if d := dado(); d < .01 {
		e.abrir("azar", s, t, 1, u.C, 3*at, 0, 0, 24)
	} else if d > .99 {
		e.abrir("azar", s, t, -1, u.C, 3*at, 0, 0, 24)
	}
	e.piso(u.T)
}

func (e *EstadoI) piso(t int64) {
	for _, n := range nombresIntra {
		a := e.Cuentas[n]
		if a.Terminada || a.Valor(e.Precio) > pisoIntra {
			continue
		}
		a.Terminada = true
		for _, s := range claves(a.Pos) {
			e.cerrar(n, s, t, e.Precio[s], 1, "CIERRE FINAL")
		}
		for _, k := range claves(a.Lotes) {
			l := a.Lotes[k]
			g := l.Cant * e.Precio["BTC"] * (1 - costoGrid)
			a.Saldo += g
			a.Ops++
			delete(a.Lotes, k)
			e.anotar(Op{T: t, Cuenta: n, Moneda: "BTC", Que: "CIERRE FINAL", Precio: e.Precio["BTC"], USD: g, Neto: g - l.Costo, Cierre: true})
		}
	}
}

// VelasIntra trae velas cerradas y seguidas. ms es la duracion de cada una.
func VelasIntra(s, marco string, ms int64, n int) ([]Vela, error) {
	var f [][]any
	if err := bajar("/klines", url.Values{"symbol": {s + "USDT"}, "interval": {marco}, "limit": {strconv.Itoa(n)}}, &f); err != nil {
		return nil, err
	}
	now := ahora().UnixMilli()
	var o []Vela
	for _, x := range f {
		if len(x) < 8 {
			return nil, fmt.Errorf("%s %s: vela incompleta", s, marco)
		}
		t, _ := x[0].(float64)
		v := Vela{T: int64(t)}
		for i, p := range []*float64{&v.O, &v.H, &v.L, &v.C} {
			y, err := numero(x[i+1])
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", s, marco, err)
			}
			*p = y
		}
		q, _ := x[7].(string)
		v.V, _ = strconv.ParseFloat(q, 64) // puede ser 0 en una vela sin operaciones
		if v.T+ms > now {
			break
		}
		if len(o) > 0 && v.T != o[len(o)-1].T+ms {
			return nil, fmt.Errorf("%s %s: velas con huecos", s, marco)
		}
		o = append(o, v)
	}
	if len(o) < velasMin {
		return nil, fmt.Errorf("%s %s: solo %d velas", s, marco, len(o))
	}
	return o, nil
}

// Intradia procesa todas las velas cerradas desde la ultima vez, en orden, y devuelve las operaciones nuevas.
func Intradia(e *EstadoI) ([]Op, error) {
	type tarea struct {
		s, k string
		ms   int64
		v    []Vela
	}
	var ts []tarea
	now := ahora().UnixMilli()
	for _, m := range []struct {
		k  string
		ms int64
	}{{"5m", 300000}, {"15m", 900000}, {"1h", 3600000}} {
		for _, s := range monedasIntra {
			if e.Ultima[s+m.k] >= now-now%m.ms-m.ms {
				continue
			}
			v, err := VelasIntra(s, m.k, m.ms, 500)
			if err != nil {
				return nil, err
			}
			ts = append(ts, tarea{s, m.k, m.ms, v})
		}
	}
	antes := len(e.Ops)
	if e.Inicio == 0 {
		e.Inicio = now
	}
	// orden por hora de cierre, para que el saldo de cada cuenta avance en el orden real
	for {
		mejor, mi, mt := -1, 0, int64(math.MaxInt64)
		for j, t := range ts {
			u := e.Ultima[t.s+t.k]
			for i := velasMin - 1; i < len(t.v); i++ {
				if u == 0 && i < len(t.v)-1 { // primera vez: empieza por la ultima vela, sin operar el pasado
					continue
				}
				if t.v[i].T > u {
					if c := t.v[i].T + t.ms; c < mt {
						mejor, mi, mt = j, i, c
					}
					break
				}
			}
		}
		if mejor < 0 {
			break
		}
		t := ts[mejor]
		switch t.k {
		case "5m":
			e.paso5(t.s, t.v[:mi+1])
		case "15m":
			e.paso15(t.s, t.v[:mi+1])
		default:
			e.paso1h(t.s, t.v[:mi+1])
		}
		e.Ultima[t.s+t.k] = t.v[mi].T
	}
	e.aviso = unir(e.paralelas(), e.horarias())
	return append([]Op(nil), e.Ops[antes:]...), nil
}

var arg = time.FixedZone("ART", -3*3600)

func plata(x float64) string {
	if x < 0 {
		return fmt.Sprintf("-$%.2f", -x)
	}
	return fmt.Sprintf("+$%.2f", x)
}
func (o Op) String() string {
	t := fmt.Sprintf("%s %s %s %s a %.6g", time.UnixMilli(o.T).In(arg).Format("02/01 15:04"), o.Cuenta, o.Que, o.Moneda, o.Precio)
	if o.Cierre || o.Neto != 0 {
		return t + " → " + plata(o.Neto)
	}
	return t + fmt.Sprintf(" ($%.0f)", o.USD)
}
func resumenI(e *EstadoI, p map[string]float64) string {
	if e.Inicio == 0 {
		return "INTRADIA: todavia sin datos"
	}
	t := "INTRADIA (papel, $100 cada una)"
	for _, n := range nombresIntra {
		a := e.Cuentas[n]
		ab := len(a.Pos) + len(a.Lotes)
		t += fmt.Sprintf("\n%s: $%.2f | %d cerradas", n, a.Valor(p), a.Ops)
		if a.Ops > 0 && n != "grilla" { // la grilla solo vende ganando: ese % engaña
			t += fmt.Sprintf(", %d%% ganadas", 100*a.Ganadas/a.Ops)
		}
		if ab > 0 {
			t += fmt.Sprintf(", %d abiertas", ab)
		}
		if a.Terminada {
			t += " | TERMINADA"
		}
	}
	return t + resumenHoras(e, p) + resumenParalelas(e, p)
}
func posicionesI(e *EstadoI, p map[string]float64) string {
	var l []string
	for _, n := range nombresIntra {
		a := e.Cuentas[n]
		for _, s := range claves(a.Pos) {
			x := a.Pos[s]
			q := "compra"
			if x.Lado < 0 {
				q = "corto"
			}
			l = append(l, fmt.Sprintf("%s %s %s: entro %.6g, ahora %.6g (%+.2f%%), stop %.6g", n, q, s, x.Entrada, p[s], x.Lado*(p[s]/x.Entrada-1)*100, x.Stop))
		}
		if len(a.Lotes) > 0 {
			c, v := 0.0, 0.0
			for _, y := range a.Lotes {
				c += y.Costo
				v += y.Cant * p["BTC"]
			}
			l = append(l, fmt.Sprintf("%s: %d compras de BTC por $%.2f, hoy valen $%.2f", n, len(a.Lotes), c, v))
		}
	}
	if x := posicionesH(e, p); x != "" {
		l = append(l, x)
	}
	return strings.Join(l, "\n")
}
