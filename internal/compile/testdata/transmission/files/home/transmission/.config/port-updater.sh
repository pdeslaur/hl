#!/bin/sh
while true; do
    if [ -f /tmp/transmission-port/port ]; then
        PORT=$(cat /tmp/transmission-port/port)
        if [ -n "$PORT" ]; then
            echo "Updating Transmission port to $PORT"
            transmission-remote http://localhost:9091 --auth "k7Qm3xW9pL:$RPC_PASSWORD" --port "$PORT"
        else
            echo "Port file exists but is empty"
        fi
    else
        echo "Port file not found at /tmp/transmission-port/port"
    fi
    sleep 60
done
