package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func igual(t *testing.T, q string, a, b float64) {
	t.Helper()
	if math.Abs(a-b) > 1e-9*(1+math.Abs(b)) {
		t.Fatalf("%s: %v != %v", q, a, b)
	}
}
func mapas(t *testing.T, q string, a, b map[string]float64) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s: %v != %v", q, a, b)
	}
	for k := range b {
		igual(t, q+" "+k, a[k], b[k])
	}
}

// Mismos datos que el motor de Python: tienen que dar lo mismo.
func TestIgualQuePython(t *testing.T) {
	var c struct {
		P, V   map[string][]float64
		Btc    [][]float64
		Sen    [][]bool
		W1, W2 map[string]float64
		S2     map[string]float64
	}
	b, err := os.ReadFile("testdata/control.json")
	if err != nil {
		t.Skip("sin datos de control")
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	m := map[string]Serie{}
	for s := range c.P {
		m[s] = Serie{c.P[s], c.V[s]}
	}
	for i := range c.Btc {
		if s, _ := Senales(c.Btc[i]); fmt.Sprint(s) != fmt.Sprint(c.Sen[i]) {
			t.Fatal(s, c.Sen[i])
		}
	}
	mapas(t, "regla", PesosRegla(m, 5.0/7), c.W1)
	mapas(t, "puntaje", Puntajes(m), c.S2)
	mapas(t, "modelo", PesosModelo(m, 5.0/7), c.W2)
	if len(c.W1) == 0 || len(c.W2) == 0 {
		t.Fatal("control vacio")
	}
}

func TestCuenta(t *testing.T) {
	a := Nueva()
	a.Ajustar(map[string]float64{"A": .15, "B": .04}, map[string]float64{"A": 2, "B": 1}, "d1") // B no llega a USD 5
	igual(t, "compra", a.Valor(map[string]float64{"A": 2}), 100-15*costo)
	if len(a.Pos) != 1 || len(a.Ajustar(map[string]float64{"A": .15}, map[string]float64{"A": 2.1}, "d1")) != 0 {
		t.Fatal("no debia operar")
	}
	if len(a.Stops(map[string]float64{"A": 1.61}, "d2")) != 0 || len(a.Stops(map[string]float64{"A": 1.6}, "d2")) != 1 {
		t.Fatal("stop")
	}
	p := map[string]float64{"A": 1.6}
	if len(a.Ajustar(map[string]float64{"A": .15}, p, "d2")) != 0 || len(a.Ajustar(map[string]float64{"A": .15}, p, "d3")) != 1 {
		t.Fatal("recompra tras stop")
	}
	b := Nueva()
	b.Efectivo = 69
	b.Stops(p, "d")
	if !b.Terminada || b.Ajustar(map[string]float64{"A": .15}, p, "d") != nil {
		t.Fatal("piso")
	}
}

func TestDePuntaAPunta(t *testing.T) {
	os.Setenv("BOT_DIR", t.TempDir())
	espera = 0
	caida := 1.0
	hueco := false
	var avisos []string
	d0 := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC) // lunes 00 UTC: decide con el domingo
	px := func(s string, ms int64) float64 {
		x := float64(ms/diaMs - 20000)
		g := .002 + .0005*float64(len(s)%5) + .0002*float64(s[0]%7)
		return 100 * math.Exp(g*x) * (1 + .03*math.Sin(x*(1+float64(s[1]%5))))
	}
	sv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sendMessage") {
			b, _ := io.ReadAll(r.Body)
			avisos = append(avisos, string(b))
			return
		}
		q := r.URL.Query()
		s := q.Get("symbol")
		if strings.HasSuffix(r.URL.Path, "/price") {
			fmt.Fprintf(w, `{"symbol":"%s","price":"%.8f"}`, s, caida*px(s, ahora().UnixMilli()))
			return
		}
		a, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
		z, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
		var f []string
		for i := a; i <= z; i += diaMs {
			if hueco && i == a+5*diaMs {
				continue
			}
			f = append(f, fmt.Sprintf(`[%d,"1","1","1","%.8f","9",%d,"%.2f"]`, i, px(s, i), i+diaMs-1, 1e6*(1.5+math.Sin(float64(i/diaMs)*float64(s[0])))))
		}
		fmt.Fprint(w, "["+strings.Join(f, ",")+"]")
	}))
	defer sv.Close()
	base, telegram = sv.URL, sv.URL
	os.Setenv("TELEGRAM_TOKEN", "SECRETO")
	os.Setenv("TELEGRAM_CHAT", "1")
	reloj := d0.Add(5 * time.Minute)
	ahora = func() time.Time { return reloj }
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(diario(true))
	if e, _ := cargar(); e.Ultimo != "" || len(avisos) != 0 {
		t.Fatal("simular no debe guardar ni avisar")
	}
	hueco = true
	if diario(false) == nil {
		t.Fatal("con huecos no debe operar")
	}
	hueco = false
	ok(diario(false))
	e, _ := cargar()
	if e.Ultimo != "2027-01-31" || len(e.Cuentas["regla"].Pos) != 3 || len(e.Cuentas["modelo"].Pos) == 0 || len(avisos) != 1 {
		t.Fatalf("%+v %v", e, avisos)
	}
	ok(diario(false)) // repetir el mismo dia no hace nada
	if len(avisos) != 1 {
		t.Fatal("se repitio el dia")
	}
	mod := fmt.Sprint(claves(e.Cuentas["modelo"].Pos))
	reloj = reloj.AddDate(0, 0, 1)
	ok(diario(false)) // lunes: el modelo mantiene
	if e, _ = cargar(); fmt.Sprint(claves(e.Cuentas["modelo"].Pos)) != mod {
		t.Fatal("el modelo cambio un lunes")
	}
	reloj = reloj.Add(5 * time.Hour)
	ok(controlar())
	n := len(avisos)
	caida = .7
	ok(controlar()) // desplome: salen todas por stop
	if e, _ = cargar(); len(enCartera(e)) != 0 || len(avisos) != n+2 {
		t.Fatal("stops", len(avisos)-n)
	}
	ok(ver())
	reloj = reloj.AddDate(0, 0, 3)
	n = len(avisos)
	ok(controlar())
	ok(controlar())
	if len(avisos) != n+1 {
		t.Fatal("aviso de falta: una vez por dia")
	}
	sv.Close()
	r, w, _ := os.Pipe()
	so := os.Stdout
	os.Stdout = w
	Avisar("x")
	os.Stdout = so
	w.Close()
	if b, _ := io.ReadAll(r); strings.Contains(string(b), "SECRETO") {
		t.Fatal("se filtro el token")
	}
}
