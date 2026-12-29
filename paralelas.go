package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"
)

// Cuentas que no buscan adivinar la proxima vela: tasa, ahorro y mezcla.
const (
	hora         = int64(3600000)
	tramoTasa    = 8 * hora
	costoAmbos   = costoGrid + costoFut // spot mas futuro, por cada dolar que se mueve
	desvioTasa   = 0.25                 // si BTC se mueve esto, se vuelve a dejar mitad y mitad
	compraAhorro = 5.0
	semana       = 7 * 24 * hora
)

// Tasa: la mitad en BTC y un corto por la misma cantidad, sin apalancar. El precio se compensa; queda la financiacion.
// No descuenta la diferencia de precio entre spot y futuro ni el riesgo de que falle el exchange.
type Tasa struct {
	Valor, Cant, Ref float64
	Ultimo           int64 // hora del ultimo cobro registrado
	Cobros           int
	Ganado, Costos   float64
	Fuente           string
	Aviso            int64
}
type Ahorro struct {
	Saldo, Cant float64
	Proxima     int64
	Compras     int
}
type cobro struct {
	T    int64
	Tasa float64
}

func (a *Ahorro) Valor(px float64) float64 { return a.Saldo + a.Cant*px }

var (
	futBinance = "https://fapi.binance.com"
	futOKX     = "https://www.okx.com"
)

func traer(u string, out any) error {
	r, err := cli.Get(u)
	if err != nil {
		return errors.New("sin conexion")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return errors.New(r.Status)
	}
	return json.NewDecoder(r.Body).Decode(out)
}

// cobrosDesde trae las tasas de BTC pagadas despues de `desde`. Usa Binance y, si no responde ahi, OKX.
func cobrosDesde(desde int64) (o []cobro, fuente string, err error) {
	num := func(t int64, s string) error {
		x, err := strconv.ParseFloat(s, 64)
		if err != nil || math.Abs(x) > .05 {
			return fmt.Errorf("tasa invalida: %q", s)
		}
		// las horas vienen con algun milisegundo de mas
		if t = (t + 60000) / hora * hora; t > desde {
			o = append(o, cobro{t, x})
		}
		return nil
	}
	leer := func() error {
		var b []struct {
			FundingTime int64
			FundingRate string
		}
		if err := traer(futBinance+"/fapi/v1/fundingRate?symbol=BTCUSDT&limit=100", &b); err != nil {
			return err
		}
		if len(b) == 0 {
			return errors.New("sin datos")
		}
		for _, x := range b {
			if err := num(x.FundingTime, x.FundingRate); err != nil {
				return err
			}
		}
		return nil
	}
	fuente = "Binance"
	if e1 := leer(); e1 != nil {
		o, fuente = nil, "OKX"
		var k struct {
			Data []struct{ FundingTime, RealizedRate string }
		}
		if err := traer(futOKX+"/api/v5/public/funding-rate-history?instId=BTC-USDT-SWAP&limit=100", &k); err != nil {
			return nil, "", fmt.Errorf("tasas: Binance %v, OKX %v", e1, err)
		}
		if len(k.Data) == 0 {
			return nil, "", fmt.Errorf("tasas: Binance %v, OKX sin datos", e1)
		}
		for _, x := range k.Data {
			t, err := strconv.ParseInt(x.FundingTime, 10, 64)
			if err != nil {
				return nil, "", errors.New("tasas: OKX hora invalida")
			}
			if err := num(t, x.RealizedRate); err != nil {
				return nil, "", err
			}
		}
	}
	sort.Slice(o, func(i, j int) bool { return o[i].T < o[j].T })
	return o, fuente, nil
}

// ajustar deja la mitad del valor en cada pata y cobra el costo de lo que se mueve.
func (a *Tasa) ajustar(px float64) {
	q := a.Valor / 2 / px
	c := math.Abs(q-a.Cant) * px * costoAmbos
	a.Valor -= c
	a.Costos += c
	a.Cant, a.Ref = q, px
}

func (e *EstadoI) cobrar(c cobro, px float64) {
	a := e.Tasa
	g := a.Cant * px * c.Tasa
	a.Valor += g
	a.Ganado += g
	a.Cobros++
	a.Ultimo = c.T
	q := "COBRA TASA"
	if g < 0 {
		q = "PAGA TASA"
	}
	e.anotar(Op{T: c.T, Cuenta: "tasa", Moneda: "BTC", Que: q, Precio: px, USD: a.Cant * px, Neto: g})
}

// paralelas corre despues de las velas. Un problema con las tasas no frena al resto.
func (e *EstadoI) paralelas() (aviso string) {
	now, px := ahora().UnixMilli(), e.Precio["BTC"]
	if px <= 0 {
		return
	}
	if len(e.MezclaBase) == 0 {
		e.MezclaBase = map[string]float64{}
		for _, n := range enMezcla() {
			e.MezclaBase[n] = e.Cuentas[n].Valor(e.Precio)
		}
	}
	if e.Ahorro == nil {
		e.Ahorro = &Ahorro{Saldo: capital, Proxima: now}
	}
	if a := e.Ahorro; now >= a.Proxima && a.Saldo >= compraAhorro {
		a.Saldo -= compraAhorro
		a.Cant += compraAhorro * (1 - costoGrid) / px
		a.Compras++
		for a.Proxima <= now {
			a.Proxima += semana
		}
		e.anotar(Op{T: now, Cuenta: "ahorro", Moneda: "BTC", Que: "COMPRA", Precio: px, USD: compraAhorro})
	}
	if e.Tasa == nil {
		e.Tasa = &Tasa{Valor: capital, Ultimo: now - now%tramoTasa}
		e.Tasa.ajustar(px)
		return
	}
	a := e.Tasa
	if now >= a.Ultimo+tramoTasa+60000 {
		cs, f, err := cobrosDesde(a.Ultimo)
		if err != nil {
			fmt.Println(err)
		} else {
			for _, c := range cs {
				e.cobrar(c, px)
			}
			a.Fuente = f
		}
		if now-a.Ultimo > 26*hora && now-a.Aviso > 24*hora {
			a.Aviso = now
			aviso = "Ojo: la cuenta tasa no recibe datos desde " + time.UnixMilli(a.Ultimo).In(arg).Format("02/01 15:04")
		}
	}
	if math.Abs(px/a.Ref-1) >= desvioTasa {
		a.ajustar(px)
	}
	return
}

func enMezcla() (o []string) {
	for _, n := range nombresIntra {
		if n != "azar" {
			o = append(o, n)
		}
	}
	return
}

// Mezcla: los $100 repartidos en partes iguales, sin volver a repartir.
func (e *EstadoI) Mezcla(p map[string]float64) float64 {
	s := 0.0
	for _, n := range claves(e.MezclaBase) {
		s += e.Cuentas[n].Valor(p) / e.MezclaBase[n]
	}
	return capital * s / float64(len(e.MezclaBase))
}

func resumenParalelas(e *EstadoI, p map[string]float64) string {
	t := ""
	if len(e.MezclaBase) > 0 {
		t += fmt.Sprintf("\nmezcla: $%.2f | partes iguales de las otras, sin azar", e.Mezcla(p))
	}
	if a := e.Tasa; a != nil {
		t += fmt.Sprintf("\ntasa: $%.2f | %d cobros, %s, costos $%.2f", a.Valor, a.Cobros, plata(a.Ganado), a.Costos)
		if a.Fuente != "" {
			t += ", " + a.Fuente
		}
	}
	if a := e.Ahorro; a != nil {
		t += fmt.Sprintf("\nahorro: $%.2f | %d compras de $%.0f", a.Valor(p["BTC"]), a.Compras, compraAhorro)
	}
	return t
}
