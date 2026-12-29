package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func leerCSV(t *testing.T, s string) (o []Vela) {
	f, err := os.Open("testdata/" + s + ".csv")
	if err != nil {
		t.Skip("sin velas historicas")
	}
	defer f.Close()
	r, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range r {
		var n [6]float64
		for i := range n {
			n[i], _ = strconv.ParseFloat(x[i], 64)
		}
		o = append(o, Vela{int64(n[0]), n[1], n[2], n[3], n[4], n[5]})
	}
	return
}

// Pasa el historial por el mismo codigo que corre en vivo.
func TestHistorial(t *testing.T) {
	ms, hs := map[string][]Vela{}, map[string][]Vela{}
	largo := math.MaxInt
	for _, s := range monedasIntra {
		v := leerCSV(t, s)
		ms[s] = v
		largo = min(largo, len(v))
		for i := 0; i+4 <= len(v); i += 4 {
			h := Vela{v[i].T, v[i].O, v[i].H, v[i].L, v[i+3].C, 0}
			for _, x := range v[i : i+4] {
				h.H, h.L, h.V = math.Max(h.H, x.H), math.Min(h.L, x.L), h.V+x.V
			}
			hs[s] = append(hs[s], h)
		}
	}
	r := rand.New(rand.NewSource(1))
	dado = r.Float64
	defer func() { dado = rand.Float64 }()
	e := nuevoI()
	ini := 0
	mes := ""
	dias := 0.0
	for i := 1200; i < largo; i++ {
		if ini == 0 {
			ini = i
			e.Inicio = ms["BTC"][i].T
		}
		for _, s := range monedasIntra {
			if ms[s][i].T != ms["BTC"][i].T {
				t.Fatal("desalineado", s)
			}
			e.paso15(s, ms[s][i+1-500:i+1])
		}
		if i%4 == 3 {
			for _, s := range monedasIntra {
				e.paso1h(s, hs[s][max(0, i/4+1-500):i/4+1])
			}
		}
		for n, a := range e.Cuentas {
			v := a.Valor(e.Precio)
			if math.IsNaN(v) || v <= 0 || len(a.Pos) > maxAbiertas {
				t.Fatal(n, v, len(a.Pos))
			}
		}
		if m := time.UnixMilli(ms["BTC"][i].T).UTC().Format("2006-01"); m != mes {
			mes = m
			t.Log(m, strings.ReplaceAll(resumenI(e, e.Precio), "\n", " ; "))
		}
		dias = float64(i-ini) / 96
	}
	t.Log("dias", dias, "\n"+resumenI(e, e.Precio), "\n"+posicionesI(e, e.Precio))
	for _, n := range nombresIntra {
		a := e.Cuentas[n]
		t.Logf("%s ops/dia %.2f costos %.2f", n, float64(a.Ops)/dias, a.Costos)
	}
	t.Log("BTC", 100*ms["BTC"][largo-1].C/ms["BTC"][ini].C)
}

func TestCuentas(t *testing.T) {
	e := nuevoI()
	e.Precio["ETH"] = 100
	e.abrir("rsi1h", "ETH", 0, -1, 100, 5, 0, 0, 24)
	e.manejar("rsi1h", "ETH", Vela{0, 100, 106, 99, 104, 1})
	igual(t, "corto con stop", e.Cuentas["rsi1h"].Saldo, 100-25*.0007*2-25*.05)
	e.abrir("ruptura15", "ETH", 0, 1, 100, 1, 1.5, 3.7, 96)
	e.manejar("ruptura15", "ETH", Vela{0, 100, 102, 99.5, 102, 1})
	e.manejar("ruptura15", "ETH", Vela{1, 102, 102, 99, 99.5, 1})
	igual(t, "mitad y stop en la entrada", e.Cuentas["ruptura15"].Saldo, 100-25*.0007*2+12.5*.015)
	igual(t, "neto anotado", e.Ops[len(e.Ops)-1].Neto, e.Cuentas["ruptura15"].Saldo-100)
	for _, c := range []float64{100, 97.9, 100} {
		e.Precio["BTC"] = c
		e.grilla(Vela{0, c, c, c, c, 1})
	}
	igual(t, "grilla ida y vuelta", e.Cuentas["grilla"].Saldo, 90+10*.999*1.02*.999)
	e.Cuentas["azar"].Saldo = 49
	e.piso(0)
	if !e.Cuentas["azar"].Terminada {
		t.Fatal("tenia que terminar")
	}
}

func TestEscuchar(t *testing.T) {
	const tok = "SECRETO"
	t.Setenv("BOT_DIR", t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", tok)
	t.Setenv("TELEGRAM_CHAT", "7")
	reloj := time.Date(2027, 1, 5, 12, 0, 30, 0, time.UTC)
	ahora = func() time.Time { return reloj }
	defer func() { ahora = func() time.Time { return time.Now().UTC() } }()
	falla := false
	fut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/fapi") {
			w.WriteHeader(451)
			return
		}
		fmt.Fprintf(w, `{"code":"0","data":[{"fundingTime":"%d","realizedRate":"0.001"},{"fundingTime":"%d","realizedRate":"0.5e-3"}]}`,
			time.Date(2027, 1, 5, 16, 0, 0, 3e6, time.UTC).UnixMilli(), time.Date(2027, 1, 5, 8, 0, 0, 0, time.UTC).UnixMilli())
	}))
	defer fut.Close()
	b0, k0 := futBinance, futOKX
	futBinance, futOKX = fut.URL, fut.URL
	defer func() { futBinance, futOKX = b0, k0 }()
	bin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "price") {
			fmt.Fprint(w, `{"price":"100"}`)
			return
		}
		if falla && r.URL.Query().Get("interval") == "1h" {
			w.WriteHeader(400)
			return
		}
		ms := int64(900000)
		switch r.URL.Query().Get("interval") {
		case "1h":
			ms = 3600000
		case "5m":
			ms = 300000
		}
		u := reloj.UnixMilli()
		u -= u % ms
		var o [][]any
		for i := int64(499); i >= 0; i-- {
			o = append(o, []any{u - i*ms, "100", "101", "99", "100", "5", 0, "500"})
		}
		json.NewEncoder(w).Encode(o)
	}))
	defer bin.Close()
	viejaB := base
	base = bin.URL
	defer func() { base = viejaB }()

	e0 := nuevoI()
	e0.Cuentas["grilla"].Base, e0.Cuentas["grilla"].Unidad = 102, 10 // la vela falsa llega a 99: tiene que comprar
	e, _, err := vuelta(e0)
	if err != nil {
		t.Fatal(err)
	}
	if e.Ultima["BTC15m"] != reloj.Truncate(15*time.Minute).UnixMilli()-900000 {
		t.Fatal("uso una vela sin cerrar")
	}
	if e, err = cargarI(); err != nil || len(e.Cuentas["grilla"].Lotes) != 1 {
		t.Fatal("la grilla no compro o no se guardo", err)
	}
	if _, ops, err := vuelta(e); err != nil || len(ops) > 0 {
		t.Fatal("proceso dos veces la misma vela", err, ops)
	}
	igual(t, "tasa al abrir", e.Tasa.Valor, 100-50*costoAmbos)
	igual(t, "ahorro", e.Ahorro.Valor(100), 100-5*.001)
	igual(t, "mezcla", e.Mezcla(e.Precio), 100)
	vuelve := reloj
	reloj = time.Date(2027, 1, 5, 16, 5, 30, 0, time.UTC)
	x, _, err := vuelta(e)
	if err != nil || x.Tasa.Cobros != 1 || x.Tasa.Fuente != "OKX" || x.Ahorro.Compras != 1 {
		t.Fatal("cobro de tasa", err, x.Tasa, x.Ahorro)
	}
	igual(t, "cobro", x.Tasa.Ganado, 50*.001)
	if x, _, err = vuelta(x); err != nil || x.Tasa.Cobros != 1 {
		t.Fatal("cobro dos veces")
	}
	reloj = time.Date(2027, 1, 12, 16, 5, 30, 0, time.UTC)
	if x, _, err = vuelta(x); err != nil || x.Ahorro.Compras != 2 || !strings.Contains(x.aviso, "tasa") {
		t.Fatal("semana", err, x.Ahorro, x.aviso)
	}
	reloj = vuelve
	falla = true
	reloj = reloj.Add(time.Hour)
	if n, _, err := vuelta(e); err == nil || n != e {
		t.Fatal("con un error no tenia que avanzar")
	}
	falla = false

	var mu sync.Mutex
	var mandados []string
	listo := make(chan bool, 1)
	tgs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "sendMessage"):
			mu.Lock()
			mandados = append(mandados, string(b))
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true}`)
		case strings.HasSuffix(r.URL.Path, "getUpdates"):
			if strings.Contains(string(b), `"offset":0`) {
				fmt.Fprint(w, `{"ok":true,"result":[{"update_id":1,"message":{"text":"/estado","chat":{"id":99}}},{"update_id":2},{"update_id":3,"message":{"text":"/estado@bot","chat":{"id":7}}},{"update_id":4,"message":{"text":"/avisos cierres","chat":{"id":7}}},{"update_id":5,"message":{"chat":{"id":7}}}]}`)
				return
			}
			select {
			case listo <- true:
			default:
			}
			time.Sleep(50 * time.Millisecond)
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
		}
	}))
	telegram = tgs.URL
	go escuchar()
	select {
	case <-listo:
	case <-time.After(20 * time.Second):
		t.Fatal("no contesto")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(mandados) != 2 || !strings.Contains(mandados[0], "grilla: $") || !strings.Contains(mandados[1], "cierres") {
		t.Fatal(mandados)
	}
	if n, _ := cargarI(); n.Avisos != "cierres" {
		t.Fatal("no guardo los avisos")
	}
	if _, err := os.Stat(filepath.Join(dir(), "intradia.json")); err != nil {
		t.Fatal(err)
	}
	telegram = "http://127.0.0.1:1"
	if err := enviar("x"); err == nil || strings.Contains(err.Error(), tok) {
		t.Fatal("el error muestra el token o no fallo", err)
	}
	// queda apuntando a una direccion local: escuchar sigue vivo y no tiene que salir a internet
}

// Scalpers sobre BTC en 5 minutos.
func TestHistorial5(t *testing.T) {
	v := leerCSV(t, "BTC5")
	e := nuevoI()
	e.Inicio = v[0].T
	for i := 500; i < len(v); i++ {
		if i >= 2400 {
			q := 0.0
			for _, x := range v[i-2399 : i+1] {
				q += x.C / 2400
			}
			e.Media1h = map[string]float64{"BTC": q}
		}
		e.paso5("BTC", v[i+1-500:i+1])
		if i%(288*60) == 0 {
			t.Log(time.UnixMilli(v[i].T).UTC().Format("2006-01-02"), strings.ReplaceAll(resumenI(e, e.Precio), "\n", " ; "))
		}
	}
	d := float64(len(v)-500) / 288
	for _, n := range nombresIntra[:4] {
		a := e.Cuentas[n]
		t.Logf("%s $%.2f ops %d (%.2f/dia) ganadas %d%% costos %.2f term %v", n, a.Valor(e.Precio), a.Ops, float64(a.Ops)/d, 100*a.Ganadas/max(a.Ops, 1), a.Costos, a.Terminada)
	}
}

// Cuanto da el azar con 40 sorteos: es la vara para las demas.
func TestAzar(t *testing.T) {
	hs := map[string][]Vela{}
	largo := math.MaxInt
	for _, s := range monedasIntra {
		v := leerCSV(t, s)
		for i := 0; i+4 <= len(v); i += 4 {
			h := Vela{v[i].T, v[i].O, v[i].H, v[i].L, v[i+3].C, 0}
			for _, x := range v[i : i+4] {
				h.H, h.L = math.Max(h.H, x.H), math.Min(h.L, x.L)
			}
			hs[s] = append(hs[s], h)
		}
		largo = min(largo, len(hs[s]))
	}
	defer func() { dado = rand.Float64 }()
	var o []float64
	for k := range 40 {
		dado = rand.New(rand.NewSource(int64(k))).Float64
		e := nuevoI()
		for i := 300; i < largo; i++ {
			for _, s := range monedasIntra {
				e.paso1h(s, hs[s][i-249:i+1])
			}
		}
		o = append(o, math.Round(e.Cuentas["azar"].Valor(e.Precio)))
	}
	sort.Float64s(o)
	t.Log(o, "media", media(o))
}

// Un estado guardado por la version anterior, con una posicion abierta, tiene que seguir igual.
func TestEstadoViejo(t *testing.T) {
	t.Setenv("BOT_DIR", t.TempDir())
	viejo := `{"Inicio":1,"Ultima":{"BTC5m":5},"Precio":{"BTC":100},"Cuentas":{"ema5":{"Saldo":99.96,"Pos":{"BTC":{"Lado":1,"Entrada":100,"USD":25,"Stop":99}},"Lotes":{}}},"Ops":null,"Avisos":"todo","Resumen":7}`
	if err := os.WriteFile(filepath.Join(dir(), "intradia.json"), []byte(viejo), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := cargarI()
	if err != nil || e.Cuentas["ema5"].Saldo != 99.96 || e.Cuentas["ema5"].Pos["BTC"].Stop != 99 || e.Avisos != "todo" || e.Cuentas["combo5"].Saldo != 100 {
		t.Fatal(err, e)
	}
	e.paralelas()
	igual(t, "mezcla arranca en 100", e.Mezcla(e.Precio), 100)
}

func TestHistorialTasa(t *testing.T) {
	v, f := leerCSV(t, "BTC5"), leerCSV(t, "tasa")
	px := map[int64]float64{}
	for _, x := range v {
		px[x.T] = x.O
	}
	e := nuevoI()
	e.Tasa = &Tasa{Valor: 100}
	aj := 0
	for _, x := range f {
		p := px[x.T]
		if p == 0 {
			continue
		}
		if e.Tasa.Ref == 0 || math.Abs(p/e.Tasa.Ref-1) >= desvioTasa {
			e.Tasa.ajustar(p)
			aj++
		}
		e.cobrar(cobro{x.T, x.O}, p)
	}
	t.Logf("tasa $%.2f cobros %d ganado %.2f costos %.2f ajustes %d", e.Tasa.Valor, e.Tasa.Cobros, e.Tasa.Ganado, e.Tasa.Costos, aj)
}
