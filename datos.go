package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// Solo datos publicos: este programa no lleva claves de ningun exchange ni sabe mandar ordenes.
var (
	base     = "https://data-api.binance.vision/api/v3"
	telegram = "https://api.telegram.org"
	cli      = &http.Client{Timeout: 20 * time.Second}
	espera   = 3 * time.Second
)

const diaMs = int64(86400000)

func bajar(ruta string, q url.Values, out any) (err error) {
	for i := 0; i < 4; i++ {
		if i > 0 {
			time.Sleep(espera * time.Duration(i))
		}
		var r *http.Response
		if r, err = cli.Get(base + ruta + "?" + q.Encode()); err != nil {
			continue
		}
		if r.StatusCode != 200 {
			r.Body.Close()
			err = fmt.Errorf("binance %s %s: %s", ruta, q.Get("symbol"), r.Status)
			if r.StatusCode == 400 {
				return // par inexistente: no insistir
			}
			continue
		}
		err = json.NewDecoder(r.Body).Decode(out)
		r.Body.Close()
		if err == nil {
			return nil
		}
	}
	return
}

func numero(v any) (float64, error) {
	s, _ := v.(string)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0, fmt.Errorf("numero invalido: %v", v)
	}
	return f, nil
}

// Velas devuelve n dias cerrados y seguidos que terminan en `dia`. Si falta uno, da error y no se opera.
func Velas(s string, n int, dia time.Time) (o Serie, err error) {
	fin := dia.UnixMilli()
	ini := fin - int64(n-1)*diaMs
	var f [][]any
	if err = bajar("/klines", url.Values{"symbol": {s + "USDT"}, "interval": {"1d"}, "limit": {strconv.Itoa(n)},
		"startTime": {strconv.FormatInt(ini, 10)}, "endTime": {strconv.FormatInt(fin, 10)}}, &f); err != nil {
		return
	}
	if len(f) != n {
		return o, fmt.Errorf("%s: llegaron %d de %d dias", s, len(f), n)
	}
	for i, x := range f {
		if len(x) < 8 {
			return o, fmt.Errorf("%s: vela incompleta", s)
		}
		if t, _ := x[0].(float64); int64(t) != ini+int64(i)*diaMs {
			return o, fmt.Errorf("%s: fechas con huecos", s)
		}
		c, e1 := numero(x[4])
		v, e2 := numero(x[7])
		if err = errors.Join(e1, e2); err != nil {
			return o, fmt.Errorf("%s: %w", s, err)
		}
		o.C, o.V = append(o.C, c), append(o.V, v)
	}
	return
}

func Precios(ss []string) (map[string]float64, error) {
	o := map[string]float64{}
	for _, s := range ss {
		var r struct{ Price any }
		if err := bajar("/ticker/price", url.Values{"symbol": {s + "USDT"}}, &r); err != nil {
			return nil, err
		}
		p, err := numero(r.Price)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s, err)
		}
		o[s] = p
	}
	return o, nil
}

// Avisar manda un mensaje por Telegram si esta configurado. Nunca muestra el token en los errores.
func Avisar(t string) {
	fmt.Println(t)
	tok, chat := os.Getenv("TELEGRAM_TOKEN"), os.Getenv("TELEGRAM_CHAT")
	if tok == "" || chat == "" {
		return
	}
	b, _ := json.Marshal(map[string]string{"chat_id": chat, "text": t})
	r, err := cli.Post(telegram+"/bot"+tok+"/sendMessage", "application/json", bytes.NewReader(b))
	if err != nil {
		fmt.Println("aviso: no se pudo conectar con Telegram")
		return
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		fmt.Println("aviso: Telegram respondio", r.Status)
	}
}
