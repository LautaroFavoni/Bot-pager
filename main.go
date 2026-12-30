// bot-paper: corre en papel las estrategias congeladas 1 (regla) y 2 (modelo),
// y ocho cuentas intradia, mas duo, duo_re, latino, latino_be, tasa, ahorro y mezcla. Plata ficticia, sin ordenes.
package main

import (
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed lista.json
var listaJSON []byte

type Estado struct {
	Inicio, Ultimo string
	BTC0, BTC      float64
	Senales        int
	Cuentas        map[string]*Cuenta
	AvisoFalta     string `json:",omitempty"`
}

var nombres = []string{"regla", "modelo"}
var ahora = func() time.Time { return time.Now().UTC() }

func dir() string {
	if d := os.Getenv("BOT_DIR"); d != "" {
		return d
	}
	return "/var/lib/bot-paper"
}
func cargar() (e Estado, err error) {
	b, err := os.ReadFile(filepath.Join(dir(), "estado.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Estado{Cuentas: map[string]*Cuenta{"regla": Nueva(), "modelo": Nueva()}}, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &e)
	}
	if err == nil {
		for _, n := range nombres {
			a := e.Cuentas[n]
			if a == nil {
				return e, fmt.Errorf("estado.json: falta la cuenta %s", n)
			}
			if a.Pos == nil {
				a.Pos = map[string]Pos{}
			}
			if a.Objetivo == nil {
				a.Objetivo = map[string]float64{}
			}
			if a.StopDia == nil {
				a.StopDia = map[string]string{}
			}
		}
	}
	return
}

// guardar escribe en un temporal y renombra, asi un corte no deja el archivo a medias.
func guardar(e Estado) error {
	b, err := json.MarshalIndent(e, "", " ")
	if err != nil {
		return err
	}
	f := filepath.Join(dir(), "estado.json")
	if err := os.WriteFile(f+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}
func anotar(cta string, ac []Accion) error {
	if len(ac) == 0 {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(dir(), "operaciones.csv"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	for _, a := range ac {
		w.Write([]string{ahora().Format(time.RFC3339), cta, a.Que, a.Moneda, strconv.FormatFloat(a.Precio, 'g', -1, 64), fmt.Sprintf("%.2f", a.USD)})
	}
	w.Flush()
	return w.Error()
}
func lista() ([]string, error) {
	b, err := os.ReadFile(filepath.Join(dir(), "lista.json"))
	if errors.Is(err, fs.ErrNotExist) {
		b, err = listaJSON, nil
	}
	var l struct{ Monedas []string }
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err == nil && len(l.Monedas) < 10 {
		err = errors.New("lista.json tiene menos de 10 monedas")
	}
	return l.Monedas, err
}
func enCartera(e Estado) map[string]bool {
	o := map[string]bool{}
	for _, a := range e.Cuentas {
		for s := range a.Pos {
			o[s] = true
		}
	}
	return o
}
func texto(ac []Accion) string {
	var t []string
	for _, a := range ac {
		t = append(t, fmt.Sprintf("  %s %s $%.2f a %g", a.Que, a.Moneda, a.USD, a.Precio))
	}
	return strings.Join(t, "\n")
}
func resumen(e Estado, p map[string]float64) string {
	t := fmt.Sprintf("BTC $%.0f, senales %d de 7 (compra desde %d)", e.BTC, e.Senales, minSen)
	for _, n := range nombres {
		a := e.Cuentas[n]
		t += fmt.Sprintf("\n%s: $%.2f", n, a.Valor(p))
		if a.Terminada {
			t += " TERMINADA"
		} else if len(a.Pos) == 0 {
			t += " en dolares"
		} else {
			t += " con " + strings.Join(claves(a.Pos), ", ")
		}
	}
	return t + fmt.Sprintf("\nBTC y esperar: $%.2f", capital*(1-costo)*e.BTC/e.BTC0)
}

// diario decide con el ultimo dia cerrado y opera (en papel) al precio del momento.
func diario(simular bool) error {
	dia := ahora().Truncate(24*time.Hour).AddDate(0, 0, -1)
	d := dia.Format("2006-01-02")
	e, err := cargar()
	if err != nil {
		return err
	}
	if e.Ultimo >= d && !simular {
		fmt.Println("el dia", d, "ya esta registrado")
		return nil
	}
	btc, err := Velas("BTC", diasBTC, dia)
	if err != nil {
		return err
	}
	_, n := Senales(btc.C)
	w1, w2 := map[string]float64{}, map[string]float64{}
	if n >= minSen {
		ss, err := lista()
		if err != nil {
			return err
		}
		m := map[string]Serie{}
		for _, s := range ss {
			if m[s], err = Velas(s, diasMon, dia); err != nil {
				return err
			}
		}
		w1 = PesosRegla(m, float64(n)/7)
		if w2 = e.Cuentas["modelo"].Objetivo; dia.Weekday() == time.Sunday {
			w2 = PesosModelo(m, float64(n)/7)
		}
	}
	nec := enCartera(e)
	for _, w := range []map[string]float64{w1, w2} {
		for s := range w {
			nec[s] = true
		}
	}
	p, err := Precios(claves(nec))
	if err != nil {
		return err
	}
	if e.Inicio == "" {
		e.Inicio, e.BTC0 = d, fin(btc.C)
	}
	falta := ""
	if e.Ultimo != "" {
		if u, err := time.Parse("2006-01-02", e.Ultimo); err == nil && dia.Sub(u) > 24*time.Hour {
			falta = "\nOjo: no corrio desde " + e.Ultimo
		}
	}
	e.Ultimo, e.BTC, e.Senales = d, fin(btc.C), n
	e.Cuentas["modelo"].Objetivo = w2
	det := ""
	acs := map[string][]Accion{}
	for nom, w := range map[string]map[string]float64{"regla": w1, "modelo": w2} {
		a := e.Cuentas[nom]
		acs[nom] = append(a.Stops(p, d), a.Ajustar(w, p, d)...)
	}
	for _, nom := range nombres {
		if len(acs[nom]) > 0 {
			det += "\n" + nom + ":\n" + texto(acs[nom])
		}
	}
	msg := "PAPEL " + d + "\n" + resumen(e, p) + det + falta
	if simular {
		fmt.Println("SIMULACION, no se guarda nada\n" + msg)
		ss, err := lista()
		if err != nil {
			return err
		}
		if _, err = Precios(ss); err != nil {
			return fmt.Errorf("revisar lista de monedas: %w", err)
		}
		fmt.Println("Las", len(ss), "monedas de la lista cotizan en Binance.")
		return nil
	}
	if err := guardar(e); err != nil {
		return err
	}
	for _, nom := range nombres {
		if err := anotar(nom, acs[nom]); err != nil {
			return err
		}
	}
	if i, err := cargarI(); err == nil && i.Inicio > 0 {
		msg += "\n\n" + resumenI(i, i.Precio)
	}
	Avisar(msg)
	return nil
}

// controlar corre cada hora: ejecuta stops al precio del momento y avisa si falto la corrida diaria.
func controlar() error {
	e, err := cargar()
	if err != nil || e.Ultimo == "" {
		return err
	}
	ayer, hoy := ahora().AddDate(0, 0, -1).Format("2006-01-02"), ahora().Format("2006-01-02")
	cambio := false
	if e.Ultimo < ayer && ahora().Hour() >= 1 && e.AvisoFalta != hoy {
		Avisar("Ojo: la revision diaria de " + ayer + " no se hizo. Ultima: " + e.Ultimo)
		e.AvisoFalta, cambio = hoy, true
	}
	if c := enCartera(e); len(c) > 0 {
		p, err := Precios(claves(c))
		if err != nil {
			return err
		}
		for _, n := range nombres {
			if ac := e.Cuentas[n].Stops(p, hoy); len(ac) > 0 {
				if err := guardar(e); err != nil {
					return err
				}
				if err := anotar(n, ac); err != nil {
					return err
				}
				Avisar("PAPEL " + n + "\n" + texto(ac))
			}
		}
	}
	if cambio {
		return guardar(e)
	}
	return nil
}

// textoDiario arma el estado de las estrategias 1 y 2 con precios del momento.
func textoDiario(conPos bool) (string, error) {
	e, err := cargar()
	if err != nil {
		return "", err
	}
	if e.Ultimo == "" {
		return "Las estrategias diarias todavia no corrieron.", nil
	}
	p, err := Precios(claves(enCartera(e)))
	if err != nil {
		return "", err
	}
	t := "DIARIAS desde " + e.Inicio + ", ultima revision " + e.Ultimo + "\n" + resumen(e, p)
	if conPos {
		for _, n := range nombres {
			for _, s := range claves(e.Cuentas[n].Pos) {
				x := e.Cuentas[n].Pos[s]
				t += fmt.Sprintf("\n%s %s: entro %.6g, ahora %.6g (%+.1f%%), stop %.6g", n, s, x.Entrada, p[s], (p[s]/x.Entrada-1)*100, x.Entrada*(1-stopPct))
			}
		}
	}
	return t, nil
}

func ver() error {
	t, err := textoDiario(true)
	if err != nil {
		return err
	}
	i, err := cargarI()
	if err != nil {
		return err
	}
	fmt.Println(t + "\n\n" + resumenI(i, i.Precio))
	if x := posicionesI(i, i.Precio); x != "" {
		fmt.Println(x)
	}
	return nil
}

func main() {
	cmd := ""
	if len(os.Args) == 2 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "ver":
		err = ver()
	case "simular":
		err = diario(true)
	case "escuchar":
		err = escuchar()
	case "aviso":
		Avisar("bot-paper: prueba de aviso")
	case "diario", "controlar":
		var f *os.File
		if f, err = os.OpenFile(filepath.Join(dir(), "bloqueo"), os.O_CREATE|os.O_RDWR, 0o600); err == nil {
			if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err == nil {
				if cmd == "diario" {
					err = diario(false)
				} else {
					err = controlar()
				}
			}
		}
		if err != nil {
			Avisar("bot-paper: fallo " + cmd + ": " + err.Error())
			os.Exit(1)
		}
	default:
		fmt.Println("uso: bot-paper escuchar | diario | controlar | ver | simular | aviso")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
