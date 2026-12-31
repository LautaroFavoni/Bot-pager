package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// duo y latino: 20 monedas, se procesan en cada cierre de hora.
// duo = la regla de tendencia mas compras despues de caidas violentas, en una sola cuenta y sin deuda.
// duo_re = duo con compras de 8,3% y hasta dos recompras, a 1 y 2 movimientos diarios normales de baja.
// latino = indicadores de TradingLatino en velas diarias, compra y vende en corto.
// latino_be = las mismas entradas; al ganar lo que arriesgaba cierra la mitad y mueve el stop a la entrada.
const (
	horasReb   = 720      // ventana para medir el movimiento y el volumen normales
	caidaReb   = 6.0      // desvios que tiene que caer en una hora
	volReb     = 3.0      // veces el volumen normal
	parteReb   = 0.125    // del total por compra
	parteRe    = 1.0 / 12 // duo_re: hasta 3 compras de este tamaño por moneda
	maxRecomp  = 2
	maxReb     = 4
	duraReb    = 24 * hora
	costoLat   = 0.001 // por lado
	adxLat     = 23.0
	stopLat    = 1.5 // ATR
	objLat     = 3.0 // ATR
	atrasIni   = 24 * hora
	diasLatino = 500
)

type Duo struct {
	C            *Cuenta // efectivo y compras por tendencia
	Reb          map[string]*PosI
	Ops, Ganadas int
}
type Horarias struct {
	Inicio, Ultima int64 // horas de cierre, en ms
	Precio         map[string]float64
	Duo            *Duo
	DuoRe          *Duo // se sumo el 2026-12-30
	Latino         *CuentaI
	LatinoBE       *CuentaI // se sumo el 2026-12-30
	Falla, Aviso   int64
}

func (d *Duo) Valor(p map[string]float64) float64 {
	v := d.C.Valor(p)
	for s, x := range d.Reb {
		v += x.USD * p[s] / x.Entrada
	}
	return v
}

type senalLat struct {
	s    string
	lado float64
	atr  float64
}
type decision struct {
	w   map[string]float64
	lat []senalLat
}

// indLatino da, en la ultima vela: Squeeze Momentum (LazyBear) de las tres ultimas, ADX de las dos ultimas, ATR 14 y EMAs.
func indLatino(v []Vela) (m [3]float64, adx [2]float64, at, e10, e55 float64) {
	const n = 20
	x := make([]float64, len(v)) // cierre contra el medio del rango y de la media
	for i := n - 1; i < len(v); i++ {
		hi, lo, s := 0.0, math.Inf(1), 0.0
		for _, y := range v[i-n+1 : i+1] {
			hi, lo, s = math.Max(hi, y.H), math.Min(lo, y.L), s+y.C/n
		}
		x[i] = v[i].C - ((hi+lo)/2+s)/2
	}
	for k := range m {
		w := x[len(x)-n-(2-k) : len(x)-(2-k)]
		med, sxy, sxx := media(w), 0.0, 0.0
		for i, y := range w {
			d := float64(i) - (n-1)/2.0
			sxy += d * y
			sxx += d * d
		}
		m[k] = med + sxy/sxx*(n-1)/2
	}
	k := len(v) - 1
	tr, pl, mi := make([]float64, k), make([]float64, k), make([]float64, k)
	for i := 1; i < len(v); i++ {
		a, b := v[i-1], v[i]
		tr[i-1] = math.Max(b.H-b.L, math.Max(math.Abs(b.H-a.C), math.Abs(b.L-a.C)))
		u, d := b.H-a.H, a.L-b.L
		if u > d && u > 0 {
			pl[i-1] = u
		}
		if d > u && d > 0 {
			mi[i-1] = d
		}
	}
	const a = 1.0 / 14
	T, P, M := emaA(tr, a), emaA(pl, a), emaA(mi, a)
	dx := make([]float64, k)
	for i := range dx {
		if P[i]+M[i] > 0 {
			dx[i] = 100 * math.Abs(P[i]-M[i]) / (P[i] + M[i])
		}
	}
	A, c := emaA(dx, a), cierres(v)
	return m, [2]float64{A[k-2], A[k-1]}, fin(T), fin(ema(c, 10)), fin(ema(c, 55))
}

// senalLatino: el momentum gira, el ADX esta sobre 23 y subiendo, y las EMAs 10 y 55 acompanan.
func senalLatino(v []Vela) (lado, at float64) {
	m, a, at, e1, e2 := indLatino(v)
	if a[1] <= adxLat || a[1] <= a[0] {
		return 0, at
	}
	switch {
	case m[2] > m[1] && m[1] <= m[0] && e1 > e2:
		return 1, at
	case m[2] < m[1] && m[1] >= m[0] && e1 < e2:
		return -1, at
	}
	return 0, at
}

// caida dice cuantos desvios cayo la ultima hora, o 0 si no es una caida violenta con volumen, y el desvio de una hora.
func caida(v []Vela) (k, sd float64) {
	if len(v) < horasReb+2 {
		return 0, 0
	}
	w := v[len(v)-horasReb-2:]
	r, vol := retornos(cierres(w)), 0.0
	for _, x := range w[1 : len(w)-1] {
		vol += x.V / horasReb
	}
	sd = desvio(r[:horasReb])
	if u := fin2(v); sd > 0 && vol > 0 && u.V > volReb*vol && fin(r) < -caidaReb*sd {
		return -fin(r) / sd, sd
	}
	return 0, sd
}

func pesosDelDia(dia time.Time, ss []string) (map[string]float64, error) {
	btc, err := Velas("BTC", diasBTC, dia)
	if err != nil {
		return nil, err
	}
	_, n := Senales(btc.C)
	if n < minSen {
		return map[string]float64{}, nil
	}
	m := map[string]Serie{}
	for _, s := range ss {
		if m[s], err = Velas(s, diasMon, dia); err != nil {
			return nil, err
		}
	}
	return PesosRegla(m, float64(n)/7), nil
}

// horarias baja todo primero y recien despues toca las cuentas. Si algo falla no frena al resto del bot.
func (e *EstadoI) horarias() (aviso string) {
	if e.Horas != nil && e.Horas.DuoRe == nil {
		e.Horas.DuoRe = duoNuevo()
	}
	if e.Horas != nil && e.Horas.LatinoBE == nil {
		e.Horas.LatinoBE = cuentaLat()
	}
	if e.Horas != nil {
		e.Horas.emparejar()
	}
	now := ahora().UnixMilli()
	ult := now - now%hora
	if e.Horas != nil && e.Horas.Ultima >= ult {
		return ""
	}
	nueva := e.Horas == nil
	h := e.Horas
	if nueva {
		h = &Horarias{Inicio: ult - atrasIni, Ultima: ult - atrasIni, Precio: map[string]float64{},
			Duo:    duoNuevo(),
			Latino: cuentaLat()}
	}
	fallo := func(err error) string {
		fmt.Println("duo y latino:", err)
		if nueva {
			return ""
		}
		if h.Falla == 0 {
			h.Falla = now
		}
		if now-h.Falla > 3*hora && now-h.Aviso > 24*hora {
			h.Aviso = now
			return "Ojo: duo y latino no pueden leer precios: " + err.Error()
		}
		return ""
	}
	ss, err := lista()
	if err != nil {
		return fallo(err)
	}
	ss = append([]string(nil), ss...)
	sort.Strings(ss)
	V := map[string][]Vela{}
	for _, s := range ss {
		v, err := VelasIntra(s, "1h", hora, 1000)
		if err != nil {
			return fallo(err)
		}
		if len(v) < horasReb+30 {
			return fallo(fmt.Errorf("%s: solo %d velas de 1 hora", s, len(v)))
		}
		V[s] = v
		ult = min(ult, fin2(v).T+hora)
	}
	desde := h.Ultima
	for _, s := range ss { // si estuvo apagado mas de lo que alcanzan las velas, retoma donde puede
		if t := V[s][0].T + (horasReb+2)*hora; t > desde {
			desde = t
			aviso = "Ojo: duo y latino estuvieron sin datos y saltearon horas"
		}
	}
	dec := map[int64]decision{}
	for t := desde + hora; t <= ult; t += hora {
		if t%diaMs != 0 {
			continue
		}
		var d decision
		if d.w, err = pesosDelDia(time.UnixMilli(t-diaMs).UTC(), ss); err != nil {
			return fallo(err)
		}
		for _, s := range ss {
			v, err := VelasIntra(s, "1d", diaMs, diasLatino)
			if err != nil {
				return fallo(err)
			}
			for len(v) > 0 && fin2(v).T >= t {
				v = v[:len(v)-1]
			}
			if len(v) < 200 || fin2(v).T != t-diaMs {
				return fallo(fmt.Errorf("%s: faltan velas diarias", s))
			}
			if l, at := senalLatino(v); l != 0 {
				d.lat = append(d.lat, senalLat{s, l, at})
			}
		}
		dec[t] = d
	}
	antes := len(e.Ops)
	e.Horas = h
	for t := desde + hora; t <= ult; t += hora {
		x := map[string][]Vela{}
		for _, s := range ss {
			x[s] = V[s][:(t-V[s][0].T)/hora]
		}
		var d *decision
		if y, ok := dec[t]; ok {
			d = &y
		}
		e.pasoHora(t, x, d)
		h.Ultima = t
	}
	h.Falla = 0
	if nueva {
		aviso = "Arrancaron duo y latino, 24 horas atras con precios reales."
		if len(e.Ops) == antes {
			aviso += " En ese tiempo ninguna tuvo señal."
		}
		for _, o := range e.Ops[antes:] {
			aviso += "\n" + o.String()
		}
		aviso += fmt.Sprintf("\nduo: $%.2f\nlatino: $%.2f", h.Duo.Valor(h.Precio), h.Latino.Valor(h.Precio))
	}
	return aviso
}

// pasoHora recibe, por moneda, las velas cerradas hasta t. d viene solo al cerrar el dia UTC.
func (e *EstadoI) pasoHora(t int64, v map[string][]Vela, d *decision) {
	h := e.Horas
	p := h.Precio
	for s, x := range v {
		p[s] = fin2(x).C
	}
	if h.DuoRe == nil {
		h.DuoRe = duoNuevo()
	}
	e.pasoDuo("duo", h.Duo, false, t, v, d)
	e.pasoDuo("duo_re", h.DuoRe, true, t, v, d)
	if h.LatinoBE == nil {
		h.LatinoBE = cuentaLat()
	}
	e.pasoLatino("latino", h.Latino, false, t, v, d)
	e.pasoLatino("latino_be", h.LatinoBE, true, t, v, d)
}

// emparejar: si latino_be se instalo despues de la primera entrada de latino, la copia tal cual estaba.
// Solo vale mientras latino no cerro nada y latino_be no opero nunca.
func (h *Horarias) emparejar() {
	a, b := h.Latino, h.LatinoBE
	if b == nil || a.Ops > 0 || b.Ops > 0 || len(a.Pos) == 0 || len(b.Pos) > 0 || b.Saldo != capital {
		return
	}
	b.Saldo, b.Costos = a.Saldo, a.Costos
	for s, x := range a.Pos {
		y := *x
		b.Pos[s] = &y
	}
}

func duoNuevo() *Duo { return &Duo{C: Nueva(), Reb: map[string]*PosI{}} }
func cuentaLat() *CuentaI {
	return &CuentaI{Saldo: capital, Pos: map[string]*PosI{}, Lotes: map[string]Lote{}}
}

func (e *EstadoI) pasoDuo(n string, a *Duo, re bool, t int64, v map[string][]Vela, d *decision) {
	p := e.Horas.Precio
	if a.C.Terminada {
		return
	}
	cerrada := func(neto float64) {
		a.Ops++
		if neto > 0 {
			a.Ganadas++
		}
	}
	ventaReb := func(s, que string) {
		x := a.Reb[s]
		u := x.USD * p[s] / x.Entrada * (1 - costo)
		a.C.Efectivo += u
		neto := u - x.USD*(1+costo)
		delete(a.Reb, s)
		cerrada(neto)
		e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: que, Precio: p[s], USD: u, Neto: neto, Cierre: true})
	}
	venta := func(s, que string, usd, entrada float64, total bool) {
		neto := usd*(1-costo) - usd/p[s]*entrada*(1+costo)
		if total {
			cerrada(neto)
		}
		e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: que, Precio: p[s], USD: usd, Neto: neto, Cierre: total})
	}
	for _, s := range claves(a.Reb) {
		if t-a.Reb[s].Desde >= duraReb {
			ventaReb(s, "VENDE A LAS 24 H")
			continue
		}
		if x, u := a.Reb[s], fin2(v[s]); re && u.T >= x.Desde {
			for x.Recompras < maxRecomp {
				px := x.Base * (1 - float64(x.Recompras+1)*x.Mov)
				if u.L > px {
					break
				}
				x.Recompras++
				px = math.Min(px, u.O)
				q := math.Min(x.Unidad, a.C.Efectivo/(1+costo))
				if q < minimo {
					continue
				}
				a.C.Efectivo -= q * (1 + costo)
				cant := x.USD/x.Entrada + q/px
				x.USD += q
				x.Entrada = x.USD / cant // promedio
				e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: fmt.Sprintf("RECOMPRA %d", x.Recompras), Precio: px, USD: q})
			}
		}
	}
	dia := time.UnixMilli(t - 1).UTC().Format("2006-01-02")
	for _, s := range claves(a.C.Pos) {
		if x := a.C.Pos[s]; p[s] <= x.Entrada*(1-stopPct) {
			venta(s, "STOP", x.Cant*p[s], x.Entrada, true)
			a.C.vender(s, p[s], 0)
			a.C.StopDia[s] = dia
		}
	}
	if a.Valor(p) <= pisoIntra {
		for _, s := range claves(a.Reb) {
			ventaReb(s, "CIERRE FINAL")
		}
		for _, s := range claves(a.C.Pos) {
			x := a.C.Pos[s]
			venta(s, "CIERRE FINAL", x.Cant*p[s], x.Entrada, true)
			a.C.vender(s, p[s], 0)
		}
		a.C.Terminada = true
		return
	}
	if d != nil {
		w, k := map[string]float64{}, a.Valor(p)/a.C.Valor(p) // los pesos son sobre el total, con lo que tenga rebote
		for s, x := range d.w {
			w[s] = x * k
		}
		ent := map[string]float64{}
		for s, x := range a.C.Pos {
			ent[s] = x.Entrada
		}
		// no puede comprar por mas de lo que hay en efectivo
		nec := 0.0
		for s, x := range w {
			nec += math.Max(0, x*a.C.Valor(p)-a.C.Pos[s].Cant*p[s])
		}
		libre := a.C.Efectivo * .995
		for s, x := range a.C.Pos {
			if _, ok := w[s]; !ok {
				libre += x.Cant * p[s] * .995
			}
		}
		if nec > libre && nec > 0 {
			for s := range w {
				if u := a.C.Pos[s].Cant * p[s] / a.C.Valor(p); w[s] > u {
					w[s] = u + (w[s]-u)*libre/nec
				}
			}
		}
		for _, y := range a.C.Ajustar(w, p, dia) {
			switch y.Que {
			case "VENDE", "REDUCE":
				venta(y.Moneda, y.Que, y.USD, ent[y.Moneda], y.Que == "VENDE")
			default:
				e.anotar(Op{T: t, Cuenta: n, Moneda: y.Moneda, Que: y.Que + " TENDENCIA", Precio: y.Precio, USD: y.USD})
			}
		}
	}
	type cand struct {
		s     string
		k, sd float64
	}
	var cs []cand
	for _, s := range claves(v) {
		if k, sd := caida(v[s]); k > 0 && a.Reb[s] == nil {
			cs = append(cs, cand{s, k, sd})
		}
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].k > cs[j].k })
	val, tam := a.Valor(p), parteReb
	if re {
		tam = parteRe
	}
	for _, c := range cs {
		u := math.Min(val*tam, a.C.Efectivo/(1+costo))
		if len(a.Reb) >= maxReb || u < minimo {
			break
		}
		a.C.Efectivo -= u * (1 + costo)
		x := &PosI{Lado: 1, Entrada: p[c.s], USD: u, Desde: t}
		if re {
			x.Base, x.Unidad, x.Mov = p[c.s], u, c.sd*math.Sqrt(24)
		}
		a.Reb[c.s] = x
		e.anotar(Op{T: t, Cuenta: n, Moneda: c.s, Que: "COMPRA REBOTE", Precio: p[c.s], USD: u})
	}
}

func (e *EstadoI) pasoLatino(n string, a *CuentaI, be bool, t int64, v map[string][]Vela, d *decision) {
	p := e.Horas.Precio
	if a.Terminada {
		return
	}
	cerrar := func(s, que string, px float64) {
		x := a.Pos[s]
		c := x.USD * costoLat
		g := x.Lado*(px/x.Entrada-1)*x.USD - c
		a.Saldo += g
		a.Costos += c
		a.Ops++
		if x.Neto+g > 0 {
			a.Ganadas++
		}
		delete(a.Pos, s)
		e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: que, Precio: px, USD: x.USD, Neto: x.Neto + g, Cierre: true})
	}
	for _, s := range claves(a.Pos) {
		x, u := a.Pos[s], fin2(v[s])
		enContra, aFavor := u.L, u.H
		if x.Lado < 0 {
			enContra, aFavor = u.H, u.L
		}
		if x.Lado*(enContra-x.Stop) <= 0 { // si toca las dos en la misma hora, cuenta el stop
			px := x.Stop
			if x.Lado*(u.O-x.Stop) < 0 {
				px = u.O
			}
			if x.Mitad {
				cerrar(s, "BREAK EVEN", px)
			} else {
				cerrar(s, "STOP", px)
			}
			continue
		}
		if m := x.Entrada + x.Lado*x.R; be && !x.Mitad && x.Lado*(aFavor-m) >= 0 {
			q := x.USD / 2
			g := x.Lado*(m/x.Entrada-1)*q - q*costoLat
			a.Saldo += g
			a.Costos += q * costoLat
			x.USD -= q
			x.Neto += g
			x.Mitad, x.Stop = true, x.Entrada
			e.anotar(Op{T: t, Cuenta: n, Moneda: s, Que: "CIERRA MITAD Y STOP A LA ENTRADA", Precio: m, USD: q, Neto: g})
		}
		if x.Lado*(aFavor-x.Obj) >= 0 {
			cerrar(s, "OBJETIVO", x.Obj)
		}
	}
	if a.Valor(p) <= pisoIntra {
		for _, s := range claves(a.Pos) {
			cerrar(s, "CIERRE FINAL", p[s])
		}
		a.Terminada = true
		return
	}
	if d == nil {
		return
	}
	for _, y := range d.lat {
		if a.Pos[y.s] != nil || len(a.Pos) >= maxAbiertas || y.atr <= 0 {
			continue
		}
		px, u := p[y.s], a.Valor(p)*parte
		c := u * costoLat
		a.Saldo -= c
		a.Costos += c
		a.Pos[y.s] = &PosI{Lado: y.lado, Entrada: px, USD: u, R: stopLat * y.atr, Stop: px - y.lado*stopLat*y.atr, Obj: px + y.lado*objLat*y.atr, Desde: t, Neto: -c}
		q := "COMPRA"
		if y.lado < 0 {
			q = "VENDE EN CORTO"
		}
		e.anotar(Op{T: t, Cuenta: n, Moneda: y.s, Que: q, Precio: px, USD: u})
	}
}

// preciosH completa los precios p con los ultimos de cada hora.
func (h *Horarias) preciosH(p map[string]float64) map[string]float64 {
	o := map[string]float64{}
	for s, x := range h.Precio {
		o[s] = x
	}
	for s, x := range p {
		o[s] = x
	}
	return o
}

// monedasAbiertas son las que hacen falta para valuar todo lo intradia.
func (e *EstadoI) monedasAbiertas() []string {
	m := map[string]bool{}
	for _, s := range monedasIntra {
		m[s] = true
	}
	if h := e.Horas; h != nil {
		for _, a := range []*Duo{h.Duo, h.DuoRe} {
			if a == nil {
				continue
			}
			for s := range a.C.Pos {
				m[s] = true
			}
			for s := range a.Reb {
				m[s] = true
			}
		}
		for s := range h.Latino.Pos {
			m[s] = true
		}
		if h.LatinoBE != nil {
			for s := range h.LatinoBE.Pos {
				m[s] = true
			}
		}
	}
	return claves(m)
}

func resumenHoras(e *EstadoI, p map[string]float64) string {
	h := e.Horas
	if h == nil {
		return ""
	}
	p = h.preciosH(p)
	linea := func(n string, v float64, ops, gan, ab int, term bool) string {
		t := fmt.Sprintf("\n%s: $%.2f | %d cerradas", n, v, ops)
		if ops > 0 {
			t += fmt.Sprintf(", %d%% ganadas", 100*gan/ops)
		}
		if ab > 0 {
			t += fmt.Sprintf(", %d abiertas", ab)
		}
		if term {
			t += " | TERMINADA"
		}
		return t
	}
	d, l := h.Duo, h.Latino
	t := linea("duo", d.Valor(p), d.Ops, d.Ganadas, len(d.C.Pos)+len(d.Reb), d.C.Terminada)
	if d = h.DuoRe; d != nil {
		t += linea("duo_re", d.Valor(p), d.Ops, d.Ganadas, len(d.C.Pos)+len(d.Reb), d.C.Terminada)
	}
	t += linea("latino", l.Valor(p), l.Ops, l.Ganadas, len(l.Pos), l.Terminada)
	if b := h.LatinoBE; b != nil {
		t += linea("latino_be", b.Valor(p), b.Ops, b.Ganadas, len(b.Pos), b.Terminada)
	}
	return t
}

func posicionesH(e *EstadoI, p map[string]float64) string {
	h := e.Horas
	if h == nil {
		return ""
	}
	p = h.preciosH(p)
	var l []string
	for i, a := range []*Duo{h.Duo, h.DuoRe} {
		n := []string{"duo", "duo_re"}[i]
		if a == nil {
			continue
		}
		for _, s := range claves(a.C.Pos) {
			x := a.C.Pos[s]
			l = append(l, fmt.Sprintf("%s tendencia %s: entro %.6g, ahora %.6g (%+.2f%%), stop %.6g", n, s, x.Entrada, p[s], (p[s]/x.Entrada-1)*100, x.Entrada*(1-stopPct)))
		}
		for _, s := range claves(a.Reb) {
			x := a.Reb[s]
			r := ""
			if x.Recompras < maxRecomp && x.Mov > 0 {
				r = fmt.Sprintf(", recompra en %.6g", x.Base*(1-float64(x.Recompras+1)*x.Mov))
			}
			l = append(l, fmt.Sprintf("%s rebote %s: $%.2f, promedio %.6g, ahora %.6g (%+.2f%%)%s, vende %s", n, s, x.USD, x.Entrada, p[s], (p[s]/x.Entrada-1)*100, r, time.UnixMilli(x.Desde+duraReb).In(arg).Format("02/01 15:04")))
		}
	}
	for _, n := range []string{"latino", "latino_be"} {
		a := h.Latino
		if n == "latino_be" {
			a = h.LatinoBE
		}
		if a == nil {
			continue
		}
		for _, s := range claves(a.Pos) {
			x := a.Pos[s]
			q := "compra"
			if x.Lado < 0 {
				q = "corto"
			}
			if x.Mitad {
				q += " (queda la mitad)"
			}
			l = append(l, fmt.Sprintf("%s %s %s: entro %.6g, ahora %.6g (%+.2f%%), stop %.6g, objetivo %.6g", n, q, s, x.Entrada, p[s], x.Lado*(p[s]/x.Entrada-1)*100, x.Stop, x.Obj))
		}
	}
	return strings.Join(l, "\n")
}
