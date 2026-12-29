# bot-paper

Corre en papel, con USD 100 ficticios cada una, la regla de tendencia (estrategia 1) y el modelo de 27 señales (estrategia 2).
No lleva claves de ningún exchange ni código para mandar órdenes.

## Instalar

    git clone https://github.com/LautaroFavoni/Bot-pager.git
    cd Bot-pager && sudo ./instalar.sh

## Usar

    sudo bot-paper ver                          # saldos, posiciones y stops
    sudo bot-paper simular                      # qué haría ahora, sin guardar nada
    sudo systemctl start bot-paper@diario       # corre la revisión ahora
    journalctl -u 'bot-paper@*' -n 50           # registro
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
