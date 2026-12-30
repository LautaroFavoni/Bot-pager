package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const ayuda = `Comandos:
/estado - saldo de todas las cuentas
/posiciones - que hay abierto ahora
/operaciones - ultimas 15 intradia
/hoy - resultado intradia del dia
/estrategias - que hace cada una
/avisos resumen | cierres | todo | nada
Todo es plata ficticia.`

var cliLargo = &http.Client{Timeout: 45 * time.Second}

// tg llama a la API de Telegram. Los errores nunca incluyen la direccion, porque lleva el token.
func tg(metodo string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := cliLargo.Post(telegram+"/bot"+os.Getenv("TELEGRAM_TOKEN")+"/"+metodo, "application/json", bytes.NewReader(b))
	if err != nil {
		return errors.New("telegram: sin conexion")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("telegram %s: %s", metodo, r.Status)
	}
	if out == nil {
		return nil
	}
	if json.NewDecoder(r.Body).Decode(out) != nil {
		return errors.New("telegram: respuesta invalida")
	}
	return nil
}

func enviar(t string) error {
	if r := []rune(t); len(r) > 4000 {
		t = string(r[:4000]) + "\n(cortado)"
	}
	return tg("sendMessage", map[string]string{"chat_id": os.Getenv("TELEGRAM_CHAT"), "text": t}, nil)
}

func responder(e *EstadoI, txt string) string {
	c := strings.Fields(strings.ToLower(txt))
	if len(c) == 0 {
		return ""
	}
	cmd, _, _ := strings.Cut(strings.TrimPrefix(c[0], "/"), "@")
	switch cmd {
	case "estado", "posiciones":
		t, err := textoDiario(cmd == "posiciones")
		if err != nil {
			t = "No pude leer las diarias: " + err.Error()
		}
		p, nota := e.Precio, ""
		if e.Inicio > 0 { // precios del momento
			if q, err := Precios(e.monedasAbiertas()); err == nil {
				p = q
			} else {
				nota = "\n(precios de la ultima vela)"
			}
		}
		if cmd == "estado" {
			return t + "\n\n" + resumenI(e, p) + nota
		}
		x := posicionesI(e, p)
		if x == "" {
			x = "nada abierto"
		}
		return t + "\n\nINTRADIA\n" + x + nota
	case "operaciones":
		if len(e.Ops) == 0 {
			return "Todavia no hubo operaciones intradia."
		}
		t := "Ultimas operaciones"
		for i := len(e.Ops) - 1; i >= 0 && i >= len(e.Ops)-15; i-- {
			t += "\n" + e.Ops[i].String()
		}
		return t
	case "hoy":
		n := ahora().In(arg)
		d := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, arg).UnixMilli()
		t := "Cerradas hoy (sin contar lo abierto)"
		for _, k := range append(append([]string(nil), nombresIntra...), "duo", "duo_re", "latino", "latino_be") {
			c, s := 0, 0.0
			for _, o := range e.Ops {
				if o.Cuenta == k && o.Cierre && o.T >= d {
					c++
					s += o.Neto
				}
			}
			t += fmt.Sprintf("\n%s: %d, %s", k, c, plata(s))
		}
		return t
	case "estrategias":
		t := "regla: tendencia, 3 mejores de 20 monedas, revisa cada noche\nmodelo: 27 señales, decide los domingos"
		for _, k := range nombresIntra {
			t += "\n" + k + ": " + descIntra[k]
		}
		t += "\nduo: regla de tendencia mas compras tras caidas violentas (vende a las 24 h), 20 monedas" +
			"\nduo_re: igual que duo, pero compra de a 8,3% y recompra hasta 2 veces si sigue cayendo" +
			"\nlatino: Squeeze Momentum, ADX y EMAs 10/55 en velas diarias, compra y vende en corto, 20 monedas" +
			"\nlatino_be: igual que latino, pero cierra la mitad al ganar lo que arriesgaba y mueve el stop a la entrada"
		t += "\nmezcla: los $100 en partes iguales entre las intradia, sin azar" +
			"\ntasa: compra BTC y vende en corto lo mismo; cobra la financiacion cada 8 horas" +
			"\nahorro: compra $5 de BTC por semana y no vende"
		return t + "\nIntradia opera " + strings.Join(monedasIntra, ", ") + " (la grilla, solo BTC)."
	case "avisos":
		if len(c) == 2 && (c[1] == "resumen" || c[1] == "todo" || c[1] == "cierres" || c[1] == "nada") {
			antes := e.Avisos
			e.Avisos = c[1]
			if err := guardarI(e); err != nil {
				e.Avisos = antes
				return "No lo pude guardar: " + err.Error()
			}
			return "Listo. Avisos intradia: " + e.Avisos
		}
		return "Avisos intradia: " + e.Avisos + "\nPara cambiar: /avisos resumen (cada 4 horas), cierres, todo o nada"
	}
	return ayuda
}

func anotarI(ops []Op) error {
	if len(ops) == 0 {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(dir(), "operaciones-intradia.csv"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	for _, o := range ops {
		w.Write([]string{time.UnixMilli(o.T).UTC().Format(time.RFC3339), o.Cuenta, o.Que, o.Moneda, strconv.FormatFloat(o.Precio, 'g', -1, 64), fmt.Sprintf("%.4f", o.USD), fmt.Sprintf("%.4f", o.Neto), strconv.FormatBool(o.Cierre)})
	}
	w.Flush()
	return w.Error()
}

func filtrar(ops []Op, modo string) string {
	var l []string
	for _, o := range ops {
		if modo == "todo" || (modo == "cierres" && o.Cierre) {
			l = append(l, o.String())
		}
	}
	return strings.Join(l, "\n")
}

// vuelta procesa velas nuevas sobre una copia: si algo falla, el estado queda como estaba y se reintenta entero.
func vuelta(e *EstadoI) (*EstadoI, []Op, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return e, nil, err
	}
	n := nuevoI()
	if err := json.Unmarshal(b, n); err != nil {
		return e, nil, err
	}
	ops, err := Intradia(n)
	if err != nil {
		return e, nil, err
	}
	n.aResumen = resumir(n)
	if err := guardarI(n); err != nil {
		return e, nil, err
	}
	return n, ops, nil
}

const bloque = int64(4 * 3600000)

// resumir devuelve, una vez cada 4 horas, que se cerro en ese tiempo y como quedan los saldos.
func resumir(e *EstadoI) string {
	b := ahora().UnixMilli()
	b -= b % bloque
	if e.Resumen == 0 {
		e.Resumen = b
	}
	if b <= e.Resumen {
		return ""
	}
	desde := e.Resumen
	e.Resumen = b
	if e.Avisos != "resumen" {
		return ""
	}
	n, g := 0, 0.0
	for _, o := range e.Ops {
		if o.Cierre && o.T >= desde {
			n++
			g += o.Neto
		}
	}
	return fmt.Sprintf("%s\nDesde el ultimo resumen: %d cierres, %s", resumenI(e, e.Precio), n, plata(g))
}

func unir(ts ...string) string {
	var o []string
	for _, t := range ts {
		if t != "" {
			o = append(o, t)
		}
	}
	return strings.Join(o, "\n\n")
}

type mensaje struct {
	ID      int64 `json:"update_id"`
	Message *struct {
		Text string
		Chat struct{ ID int64 }
	}
}

// escuchar queda prendido: procesa las velas de 5 min, 15 min y 1 h y contesta comandos, solo al chat configurado.
func escuchar() error {
	e, err := cargarI()
	if err != nil {
		return err
	}
	chat := os.Getenv("TELEGRAM_CHAT")
	hayTG := os.Getenv("TELEGRAM_TOKEN") != "" && chat != ""
	if hayTG {
		type c struct {
			Command     string `json:"command"`
			Description string `json:"description"`
		}
		if err := tg("setMyCommands", map[string]any{"commands": []c{{"estado", "Saldo de todas las cuentas"}, {"posiciones", "Que hay abierto"},
			{"operaciones", "Ultimas operaciones"}, {"hoy", "Resultado del dia"}, {"estrategias", "Que hace cada una"}, {"avisos", "Resumen, cierres, todo o nada"}}}, nil); err != nil {
			fmt.Println(err)
		}
	} else {
		fmt.Println("Telegram sin configurar: corre igual, pero no contesta")
	}
	var offset int64
	var proxima, falla time.Time
	avisada := false
	for {
		if n := ahora(); !n.Before(proxima) {
			var ops []Op
			if e, ops, err = vuelta(e); err != nil {
				fmt.Println("intradia:", err)
				if falla.IsZero() {
					falla = n
				}
				if !avisada && n.Sub(falla) > time.Hour {
					avisada = true
					Avisar("bot-paper: hace una hora que falla intradia: " + err.Error())
				}
				proxima = n.Add(time.Minute)
			} else {
				falla, avisada = time.Time{}, false
				proxima = n.Truncate(5 * time.Minute).Add(5*time.Minute + 15*time.Second)
				if err := anotarI(ops); err != nil {
					fmt.Println("csv:", err)
				}
				if t := unir(filtrar(ops, e.Avisos), e.aResumen, e.aviso); t != "" {
					Avisar(t)
				}
			}
		}
		resta := int(proxima.Sub(ahora()).Seconds())
		resta = max(1, min(resta, 25))
		if !hayTG {
			time.Sleep(time.Duration(resta) * time.Second)
			continue
		}
		var r struct{ Result []mensaje }
		if err := tg("getUpdates", map[string]any{"offset": offset, "timeout": resta, "allowed_updates": []string{"message"}}, &r); err != nil {
			fmt.Println(err)
			time.Sleep(5 * time.Second)
			continue
		}
		for _, m := range r.Result {
			offset = m.ID + 1
			if m.Message == nil || strconv.FormatInt(m.Message.Chat.ID, 10) != chat {
				continue
			}
			if t := responder(e, m.Message.Text); t != "" {
				if err := enviar(t); err != nil {
					fmt.Println(err)
				}
			}
		}
	}
}
