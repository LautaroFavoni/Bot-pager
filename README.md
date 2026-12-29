# bot-paper

Corre en papel, con USD 100 ficticios cada una, la regla de tendencia (estrategia 1) y el modelo de 27 señales (estrategia 2).
Aparte corre siete cuentas intradía, también en papel, y contesta comandos por Telegram.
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
| ruptura15 | 15 min | cuerpo, volumen, EMAs, VWAP y máximo de 20 velas; mitad a 1,5R y resto a 3,7R |
| rsi1h | 1 h | RSI de 2 velas <10 o >90 a favor de la media de 200; stop 3 ATR |
| grilla | 15 min | 10 compras de BTC cada 2% de baja; vende 2% arriba; sin stop |
| azar | 1 h | entra al azar: es la vara de comparación |

En el historial las seis primeras perdieron. Están para comparar, no para copiar con plata real.
No se descuenta el costo de financiación de los futuros, y si una vela toca stop y objetivo se cuenta el stop.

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
