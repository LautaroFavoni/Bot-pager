# bot-paper

Corre en papel, con USD 100 ficticios cada una, la regla de tendencia (estrategia 1) y el modelo de 27 señales (estrategia 2).
Aparte corre ocho cuentas intradía más `tasa`, `ahorro` y `mezcla`, también en papel, y contesta comandos por Telegram.
No lleva claves de ningún exchange ni código para mandar órdenes.

## Instalar

    git clone https://github.com/LautaroFavoni/Bot-pager.git
    cd Bot-pager && sudo ./instalar.sh

## Actualizar

    cd ~/Bot-pager && git pull && sudo ./instalar.sh

Los saldos se conservan.

## Comandos de Telegram

`/estado` `/posiciones` `/operaciones` `/hoy` `/estrategias` `/avisos resumen|cierres|todo|nada`

Sólo contesta al número de chat de `/etc/bot-paper.env`. Si cambiás ese archivo: `sudo systemctl restart bot-paper`.

## Cuentas intradía

USD 100 cada una, 25% por posición, hasta 4 a la vez, sin apalancar. BTC, ETH, SOL, LINK, AVAX y SUI (la grilla, sólo BTC).
Costo por lado: 0,07% (futuros) y 0,10% en la grilla. Se cierran si bajan a USD 50.

| Cuenta | Velas | Qué hace |
|---|---|---|
| bollinger5 | 5 min | compra al cruzar bajo la banda 20,2; sale en la media; stop 2% |
| vwap5 | 5 min | entra a más de 2,5 desvíos del VWAP del día; sale en el VWAP; stop 3 ATR; máximo 4 h |
| ema5 | 5 min | EMAs 9/21/55 ordenadas y retroceso a la de 21; stop 1,5 ATR; objetivo 1,2R |
| combo5 | 5 min | Bollinger y VWAP a la vez, con el precio sobre la media de 200 h; sale como bollinger5 |
| ruptura15 | 15 min | cuerpo, volumen, EMAs, VWAP y máximo de 20 velas; mitad a 1,5R y resto a 3,7R |
| rsi1h | 1 h | RSI de 2 velas <10 o >90 a favor de la media de 200; stop 3 ATR |
| grilla | 15 min | 10 compras de BTC cada 2% de baja; vende 2% arriba; sin stop |
| azar | 1 h | entra al azar: es la vara de comparación |

Cuatro cuentas más, sobre las 20 monedas, que se revisan en cada cierre de hora (`duo` y `latino` arrancaron 24 horas atrás):

- `duo`: la regla de tendencia y, con los dólares libres, compras de 12,5% (hasta 4) cuando una moneda cae en una hora más de 6 desvíos con el triple de volumen; vende a las 24 h. Costo 0,15% por lado.
- `duo_re`: como `duo`, pero la compra tras la caída es de 8,3% y suma hasta dos recompras iguales si la moneda baja 1 y 2 movimientos diarios normales desde la primera. Vende todo a las 24 h de la primera compra. Empezó el 30/12/2026.
- `latino`: indicadores de TradingLatino en velas diarias. Entra a favor de las EMAs 10/55 cuando gira el Squeeze Momentum con ADX sobre 23 y subiendo; stop 1,5 ATR, objetivo 3 ATR; 25% por posición, compra y corto. Costo 0,10% por lado, sin financiación. Usa sólo los indicadores: no mira soportes ni volumen por precio.
- `latino_be`: mismas entradas que `latino`. Cuando la ganancia llega a 1,5 ATR (lo que arriesgaba) cierra la mitad y mueve el stop a la entrada; el resto va al objetivo de 3 ATR. Empezó el 30/12/2026.

Aparte, sin adivinar la próxima vela:

- `tasa`: $50 en BTC y un corto por la misma cantidad; cobra o paga la financiación cada 8 h (Binance; si no responde, OKX). Se reequilibra si BTC se mueve 25%. No incluye diferencia entre spot y futuro, impuestos ni riesgo del exchange.
- `ahorro`: compra $5 de BTC por semana, sin vender.
- `mezcla`: reparte $100 en partes iguales entre las intradía, sin `azar`.

En el historial todas las de la tabla, salvo `azar` según el sorteo, perdieron. Están para comparar, no para copiar con plata real.
En las cuentas de la tabla no se descuenta la financiación de los futuros, y si una vela toca stop y objetivo se cuenta el stop.

## Usar

    sudo bot-paper ver                          # saldos, posiciones y stops
    sudo bot-paper simular                      # qué haría ahora, sin guardar nada
    sudo systemctl start bot-paper@diario       # corre la revisión ahora
    journalctl -u 'bot-paper*' -n 50           # registro
    sudo cat /var/lib/bot-paper/operaciones.csv
    sudo ./instalar.sh borrar

La revisión corre a las 21:05 de Argentina y se reintenta 21:25 y 21:55; si ya se hizo, no repite.
Los stops se miran cada hora.

## Avisos por Telegram (opcional)

1. En Telegram hablale a `@BotFather`, mandá `/newbot` y copiá el token.
2. Mandale un mensaje a tu bot nuevo.
3. `sudo nano /etc/bot-paper.env` y completá `TELEGRAM_TOKEN` y `TELEGRAM_CHAT` (tu número de chat; te lo dice `@userinfobot`).
4. Probalo: `sudo bash -c 'set -a; . /etc/bot-paper.env; bot-paper aviso'`

El token es una clave: no lo compartas ni lo pegues en un chat.

## Diferencias con el paper del chat

- Compra y vende al precio del momento, no al cierre del día.
- El stop se mira cada hora, no solo al cierre.
- La lista de 20 monedas es fija. Para cambiarla, copiá `lista.json` a `/var/lib/bot-paper/lista.json` y editala.

## Compilar

    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o bot-paper-amd64 .
