package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Las señales tienen que ser las mismas que en la prueba historica.
func TestSenalesIguales(t *testing.T) {
	f, err := os.Open("testdata/esperado.csv")
	if err != nil {
		t.Skip("sin datos")
	}
	defer f.Close()
	esp := map[string][2]float64{}
	r, _ := csv.NewReader(f).ReadAll()
	for _, x := range r {
		a, _ := strconv.ParseFloat(x[3], 64)
		b, _ := strconv.ParseFloat(x[4], 64)
		esp[x[0]+x[1]+x[2]] = [2]float64{a, b}
	}
	nl, nr := 0, 0
	for _, s := range monedasIntra {
		v := leerCSV(t, s+"_1d")
		for i := 520; i < len(v); i++ {
			l, at := senalLatino(v[i+1-diasLatino : i+1])
			w := esp[fmt.Sprintf("L%s%d", s, v[i].T)]
			if l != w[0] || (l != 0 && math.Abs(at/w[1]-1) > 1e-3) {
				t.Fatal("latino distinto", s, time.UnixMilli(v[i].T).UTC(), l, at, w)
			}
			nl += int(math.Abs(l))
		}
		h := leerCSV(t, s+"_1h")
		for i := horasReb + 2; i < len(h); i++ {
			k, _ := caida(h[i+1-(horasReb+2) : i+1])
			w := esp[fmt.Sprintf("R%s%d", s, h[i].T)]
			if math.Abs(k-w[0]) > 1e-6*math.Max(1, k) {
				t.Fatal("rebote distinto", s, time.UnixMilli(h[i].T).UTC(), k, w)
			}
			if k > 0 {
				nr++
			}
		}
	}
	if nl < 50 || nr < 50 {
		t.Fatal("muy pocas señales comparadas", nl, nr)
	}
	t.Log("iguales: latino", nl, "rebote", nr)
}

// Arranque 24 horas atras contra un Binance falso: ETH se desploma a mitad de camino.
func TestArranqueAtras(t *testing.T) {
	t.Setenv("BOT_DIR", t.TempDir())
	reloj := time.Date(2027, 1, 5, 13, 0, 20, 0, time.UTC)
	ahora = func() time.Time { return reloj }
	defer func() { ahora = func() time.Time { return time.Now().UTC() } }()
	golpe := time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC).UnixMilli()
	caido := false
	bin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if caido {
			w.WriteHeader(400)
			return
		}
		ms, ok := map[string]int64{"1h": hora, "1d": diaMs}[q.Get("interval")]
		if !ok {
			t.Error("marco inesperado", q)
		}
		n, _ := strconv.ParseInt(q.Get("limit"), 10, 64)
		u := reloj.UnixMilli() / ms * ms
		if x := q.Get("endTime"); x != "" {
			u, _ = strconv.ParseInt(x, 10, 64)
		}
		var o [][]any
		for i := n - 1; i >= 0; i-- {
			T := u - i*ms
			c := 100 + .1*float64((T/ms)%2)
			if ms == diaMs { // tendencia bajista: sin compras por tendencia
				c = 1000 - float64(T/diaMs-20000)/10
			}
			v := "1000"
			if ms == hora && q.Get("symbol") == "ETHUSDT" && T >= golpe {
				c = 90
				if T == golpe {
					v = "9000"
				}
			}
			f := func(x float64) string { return strconv.FormatFloat(x, 'f', 6, 64) }
			o = append(o, []any{T, f(c), f(c * 1.001), f(c * .999), f(c), "1", 0, v})
		}
		json.NewEncoder(w).Encode(o)
	}))
	defer bin.Close()
	vieja := base
	base = bin.URL
	defer func() { base = vieja }()

	e := nuevoI()
	av := e.horarias()
	h := e.Horas
	if h == nil || h.Ultima-h.Inicio != atrasIni || h.Ultima != reloj.Truncate(time.Hour).UnixMilli() {
		t.Fatal("no arranco 24 horas atras", h)
	}
	x := h.Duo.Reb["ETH"]
	if x == nil || x.Desde != golpe+hora || !strings.Contains(av, "duo COMPRA REBOTE ETH a 90") {
		t.Fatal("no compro el rebote", av)
	}
	igual(t, "tamaño", x.USD, 12.5)
	igual(t, "duo", h.Duo.Valor(h.Precio), 100-12.5*costo)
	if e.horarias() != "" || len(e.Ops) == 0 {
		t.Fatal("proceso dos veces la misma hora")
	}
	n := len(e.Ops)
	caido = true
	reloj = reloj.Add(4 * time.Hour)
	if e.horarias() != "" || e.Horas.Falla == 0 || len(e.Ops) != n {
		t.Fatal("con Binance caido no tenia que cambiar nada")
	}
	reloj = reloj.Add(4 * time.Hour)
	if !strings.Contains(e.horarias(), "no pueden leer") {
		t.Fatal("falta el aviso")
	}
	caido = false
	reloj = time.Date(2027, 1, 6, 4, 0, 20, 0, time.UTC) // 24 h despues de comprar
	e.horarias()
	if h.Duo.Ops != 1 || h.Duo.Reb["ETH"] != nil {
		t.Fatal("no vendio a las 24 horas")
	}
	igual(t, "ida y vuelta", h.Duo.C.Efectivo, 100-2*12.5*costo)
	b, _ := json.Marshal(e)
	z := nuevoI()
	if err := json.Unmarshal(b, z); err != nil || z.Horas.Duo.C.Efectivo != h.Duo.C.Efectivo {
		t.Fatal("no se guarda bien", err)
	}
	t.Log(av, resumenHoras(e, e.Precio))
}

func TestLatinoYDuo(t *testing.T) {
	e := nuevoI()
	e.Horas = &Horarias{Precio: map[string]float64{}, Duo: &Duo{C: Nueva(), Reb: map[string]*PosI{}}, Latino: &CuentaI{Saldo: 100, Pos: map[string]*PosI{}}}
	vv := func(s string, o, h, l, c float64) map[string][]Vela {
		return map[string][]Vela{s: {{0, o, h, l, c, 1}}}
	}
	d := &decision{w: map[string]float64{"SOL": .1}, lat: []senalLat{{"SOL", -1, 4}}}
	e.pasoHora(diaMs, vv("SOL", 100, 100, 100, 100), d)
	x := e.Horas.Latino.Pos["SOL"]
	if x == nil || x.Stop != 106 || x.Obj != 88 {
		t.Fatal("corto mal armado", x)
	}
	igual(t, "duo tendencia", e.Horas.Duo.C.Pos["SOL"].Cant*100, 10)
	e.pasoHora(diaMs+hora, vv("SOL", 100, 101, 87, 90), nil)
	igual(t, "corto con objetivo", e.Horas.Latino.Saldo, 100-2*25*costoLat+25*.12)
	e.pasoHora(diaMs+2*hora, vv("SOL", 90, 90, 79, 79), nil)
	if len(e.Horas.Duo.C.Pos) != 0 || e.Horas.Duo.Ops != 1 {
		t.Fatal("no salto el stop de tendencia")
	}
	igual(t, "stop tendencia", e.Horas.Duo.C.Efectivo, 100-10*(1+costo)+7.9*(1-costo))
	igual(t, "neto anotado", e.Ops[len(e.Ops)-1].Neto, e.Horas.Duo.C.Efectivo-100)
}

func TestLatinoBE(t *testing.T) {
	arma := func(lado float64) (*EstadoI, func(h int64, o, hi, l, c float64)) {
		e := nuevoI()
		// estado de la version anterior: sin latino_be
		e.Horas = &Horarias{Precio: map[string]float64{}, Duo: &Duo{C: Nueva(), Reb: map[string]*PosI{}}, Latino: cuentaLat()}
		vela := func(h int64, o, hi, l, c float64) map[string][]Vela {
			return map[string][]Vela{"SOL": {{0, o, hi, l, c, 1}}}
		}
		e.pasoHora(diaMs, vela(0, 100, 100, 100, 100), &decision{lat: []senalLat{{"SOL", lado, 4}}})
		return e, func(h int64, o, hi, l, c float64) { e.pasoHora(diaMs+h*hora, vela(h, o, hi, l, c), nil) }
	}
	com := 2 * 25 * costoLat
	// compra: mitad a 106, vuelve a la entrada
	e, p := arma(1)
	p(1, 100, 107, 99, 105)
	b := e.Horas.LatinoBE
	if x := b.Pos["SOL"]; x == nil || !x.Mitad || x.Stop != 100 || x.USD != 12.5 || e.Horas.Latino.Pos["SOL"].Mitad {
		t.Fatal("no cerro la mitad", x)
	}
	p(2, 105, 105, 99, 101)
	igual(t, "mitad y break even", b.Saldo, 100-com+12.5*.06)
	igual(t, "neto anotado", e.Ops[len(e.Ops)-1].Neto, b.Saldo-100)
	if b.Ops != 1 || b.Ganadas != 1 || e.Horas.Latino.Pos["SOL"] == nil {
		t.Fatal("latino no tenia que salir", b)
	}
	// corto: mitad a 94 y objetivo a 88 en la misma hora
	e, p = arma(-1)
	p(1, 100, 101, 87, 90)
	igual(t, "corto al objetivo", e.Horas.LatinoBE.Saldo, 100-com+12.5*.06+12.5*.12)
	igual(t, "latino igual que antes", e.Horas.Latino.Saldo, 100-com+25*.12)
	// stop y mitad en la misma hora: cuenta el stop
	e, p = arma(1)
	p(1, 100, 107, 93, 100)
	igual(t, "stop primero", e.Horas.LatinoBE.Saldo, 100-com-25*.06)
	igual(t, "stop igual en las dos", e.Horas.Latino.Saldo, e.Horas.LatinoBE.Saldo)
	if x := resumenHoras(e, nil); !strings.Contains(x, "latino_be: $98.45 | 1 cerradas") {
		t.Fatal(x)
	}
}

func TestDuoRe(t *testing.T) {
	e := nuevoI()
	e.Horas = &Horarias{Precio: map[string]float64{}, Duo: duoNuevo(), Latino: cuentaLat()} // estado anterior: sin duo_re
	var v []Vela
	sig := func(o, l, c, vol float64) {
		n := int64(len(v))
		v = append(v, Vela{n * hora, o, math.Max(o, c), l, c, vol})
	}
	for i := 0; i < horasReb+1; i++ {
		c := 100 + .5*float64(i%2)
		sig(c, c, c, 10)
	}
	paso := func() int64 {
		h := int64(len(v)) * hora
		e.pasoHora(h, map[string][]Vela{"SOL": v}, nil)
		return h
	}
	paso()
	sig(100, 90, 90, 100) // caida violenta
	t0 := paso()
	a := e.Horas.DuoRe
	x := a.Reb["SOL"]
	if x == nil || x.Base != 90 || x.Recompras != 0 || e.Horas.Duo.Reb["SOL"] == nil {
		t.Fatal("no compro", x)
	}
	igual(t, "tamaño", x.USD, 100./12)
	n1, n2 := 90*(1-x.Mov), 90*(1-2*x.Mov)
	sig(90, n1*1.0001, 90, 10)
	paso()
	if x.Recompras != 0 {
		t.Fatal("recompro antes de tiempo")
	}
	sig(90, n1*.9999, 90, 10)
	paso()
	if x.Recompras != 1 {
		t.Fatal("no recompro")
	}
	sig(n2*.99, n2*.98, 90, 10) // abre mas abajo que el nivel: compra a la apertura
	paso()
	sig(90, 40, 90, 10) // ya no quedan recompras
	paso()
	cant := 100. / 12 * (1/90. + 1/n1 + 1/(n2*.99))
	igual(t, "invertido", x.USD, 25)
	igual(t, "promedio", x.Entrada, 25/cant)
	if x.Recompras != 2 || e.Horas.Duo.Reb["SOL"].USD != 12.5 {
		t.Fatal("recompras de mas o cambio duo")
	}
	for int64(len(v))*hora < t0+duraReb {
		sig(90, 90, 90, 10)
		paso()
	}
	if len(a.Reb) != 0 || a.Ops != 1 || a.Ganadas != 1 {
		t.Fatal("no vendio a las 24 horas de la primera", a)
	}
	igual(t, "saldo final", a.C.Efectivo, 100-25*(1+costo)+cant*90*(1-costo))
	igual(t, "duo igual que antes", e.Horas.Duo.C.Efectivo, 100-2*12.5*costo)
}

func TestEmparejar(t *testing.T) {
	h := &Horarias{Latino: cuentaLat(), LatinoBE: cuentaLat()}
	h.emparejar()
	h.Latino.Saldo = 99.975
	h.Latino.Pos["SOL"] = &PosI{Lado: 1, Entrada: 100, USD: 25, R: 6, Stop: 94, Obj: 112}
	h.emparejar()
	igual(t, "saldo copiado", h.LatinoBE.Saldo, 99.975)
	h.LatinoBE.Pos["SOL"].Stop = 100
	if h.Latino.Pos["SOL"].Stop != 94 {
		t.Fatal("comparten la posicion")
	}
	delete(h.LatinoBE.Pos, "SOL")
	h.LatinoBE.Ops = 1 // ya opero: no se vuelve a copiar
	h.emparejar()
	if len(h.LatinoBE.Pos) != 0 {
		t.Fatal("copio de nuevo")
	}
}
