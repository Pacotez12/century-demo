# Century Demo

Herramienta para configurar y probar lectores RFID de portal Century (modelo CI-S43G, firmware ChannelGate V3.1.x) desde una computadora con Windows o Linux.

Es un único ejecutable: al abrirlo levanta un servidor local y muestra la interfaz en el navegador. No necesita instalación, base de datos ni conexión a internet.

> Probada con un CI-S43G con firmware V3.1.19. Otros modelos o versiones pueden responder distinto.

## Descarga

En [Releases](https://github.com/Pacotez12/century-demo/releases/latest) están los ejecutables:

| Sistema | Archivo |
|---|---|
| Windows 10/11 (64 bits) | `century-demo-windows-amd64.exe` |
| Linux (64 bits) | `century-demo-linux-amd64` |
| Linux ARM 64 bits (Raspberry Pi, etc.) | `century-demo-linux-arm64` |

## Uso rápido

1. Conectar el lector a la red (por cable a la computadora, a un switch o a un access point).
2. Abrir el ejecutable.
   - **Windows:** doble clic (no hace falta abrir como administrador salvo que necesites usar **Configurar mi placa**). Si aparece el aviso de SmartScreen, elegir *Más información* → *Ejecutar de todas formas*. Si Windows Defender o tu antivirus bloquea el ejecutable por no estar firmado, permitilo o agregá una excepción. Cuando el firewall pregunte, permití el acceso en **red privada** para que funcione la búsqueda de equipos.
   - **Linux:** `chmod +x century-demo-linux-amd64 && ./century-demo-linux-amd64`
3. Se abre el navegador en `http://127.0.0.1:18765`. La ventana de consola tiene que quedar abierta (podés minimizarla) mientras se usa la herramienta; al cerrarla, la herramienta se detiene. Si el puerto `18765` ya está ocupado por otro programa, ejecutala con `-port 18770`.
4. En **Equipos**, tocar **Buscar equipos** o escribir la IP del lector y tocar **Conectar**.
5. Al conectar, la herramienta lee toda la configuración del lector y guarda un respaldo antes de permitir cualquier cambio.

## Conexión con el lector

El lector se comunica por estos puertos:

| Puerto | Uso |
|---|---|
| 20058/TCP | Configuración e inventario (protocolo propio del lector) |
| 80/TCP | API web del lector (listas, integraciones, alarma) |
| 5555/TCP | ADB, para leer y cambiar la red del equipo y reiniciarlo |

La computadora tiene que estar en la misma red que el lector. Si el lector tiene una IP de otra red (por ejemplo `10.10.60.13` y la computadora está en `192.168.1.x`):

- **Buscar equipos** lo detecta igual si está conectado por cable directo y lo marca como *Otra red*.
- **Configurar mi placa** (aparece junto a un equipo detectado como *Otra red*) agrega a la computadora una IP temporal en la red del lector. En Windows hay que abrir la herramienta *como administrador* para que funcione; en Linux usa NetworkManager.
- También se puede asignar a mano una IP de esa red a la placa de la computadora.

### Mensajes al conectar

- **No hay ninguna Century respondiendo en esa IP:** el equipo está apagado, desconectado, o la IP o la red no son las correctas.
- **Hay un equipo en esa IP, pero no es una Century:** la IP corresponde a otro aparato (un router, una impresora).
- **La Century trabó su puerto de configuración:** es una falla conocida del equipo. Usar **Reiniciar equipo** y esperar un minuto y medio antes de volver a conectar.

## Secciones

| Sección | Qué permite |
|---|---|
| **Equipos** | Buscar lectores en la red y conectar por IP (el reinicio aparece acá solo si el puerto de configuración quedó trabado; normalmente está en **Equipo**). |
| **Inventario** | Lectura en vivo: EPC, antena, cantidad de lecturas, RSSI, primera y última lectura. Filtro por EPC, exportación a CSV y contador de personas entrada/salida. |
| **Antenas** | Encender o apagar cada antena, potencia (0–33 dBm) y tiempo de permanencia. |
| **Radio** | Banda de frecuencia, modo de inventario, session/target Gen2 y filtro RSSI. |
| **Funcionamiento** | Modo de trabajo (automático o por infrarrojo), modo autónomo, alarma unificada y heartbeat. |
| **Sonido y alarma** | Beep y luz, volumen, tiempos de alarma y **Probar alarma 2 s**. |
| **Listas** | Ver y exportar a CSV las etiquetas permitidas y bloqueadas; activar o desactivar el chequeo de permitidas. El firmware no expone la edición de las listas, del modo de lista ni de los parámetros del chequeo: se cambian con el software del fabricante. |
| **Integraciones** | Servidor HTTP al que reporta el equipo, rol maestro/esclavo, clúster de portales y servidores EPC de seguridad. |
| **Equipo** | Nombre y códigos, reloj (sincronizar con la PC), red del equipo (IP fija o DHCP), exportar e importar la configuración completa. |

Cada cambio se aplica al tocar **Aplicar** en su sección. Después de aplicar, la herramienta vuelve a leer el valor del lector y muestra en **Resultado del último cambio** si quedó guardado. Mientras se aplica un cambio, el inventario se pausa y se reanuda solo.

## Límites del equipo

En pruebas sobre la Century CI-S43G (firmware V3.1.19), estos parámetros **no son modificables** desde afuera aunque la API los acepte:

- **Banda de frecuencia (`rfid_config.freq_band`):** queda fija de fábrica (en el equipo probado, banda 1 / FCC). Incluso escribiéndola en la base interna y reiniciando, la radio sigue reportando banda 1.
- **Modo de trabajo (`work_mode`):** el equipo acepta el cambio pero no lo aplica.
- **Número de puerta del clúster (`gate_number`):** el equipo acepta el cambio pero no lo aplica.

La herramienta muestra esos tres campos deshabilitados con el valor que reporta el lector y no los envía al aplicar ni al importar.

Además, el equipo no expone por su API los parámetros **Q value**, **perfil de enlace (link profile)**, **fastID** ni **tagfocus**.

## Respaldos y configuración

- Cada conexión guarda un respaldo JSON de toda la configuración del lector en:
  - Windows: `%APPDATA%\century-demo\respaldos\`
  - Linux: `~/.config/century-demo/respaldos/`
- **Exportar config** descarga la configuración actual; **Importar config** muestra los cambios detectados antes de aplicarlos y escribe solo esos. Sirve para copiar la configuración de un lector a otro. No copia la red, el reloj ni las listas.

## Cuidados

- **Cambiar la red del equipo** (sección Equipo) corta la conexión. Hay que reconectar con la IP nueva, desde una computadora que esté en esa red. Anotar la IP nueva antes de aplicar.
- **El reloj del lector** se atrasa al reiniciarlo. La herramienta avisa cuando la diferencia con la computadora es grande; usar **Sincronizar con mi PC**.
- **Probar alarma** con *Beep y luz* apagado ofrece encenderlo solo durante la prueba y lo vuelve a apagar al terminar.
- El lector acepta una sola conexión de configuración a la vez. Cerrar otros programas que estén conectados al puerto 20058 antes de usar la herramienta.

## Opciones de línea de comandos

```
century-demo [-port 18765] [-no-browser] [-simulado]
```

- `-port`: puerto local de la interfaz (por defecto 18765).
- `-no-browser`: no abrir el navegador automáticamente.
- `-simulado`: usa un equipo simulado en memoria (sin hardware real), útil para pruebas.

Si la herramienta ya está abierta, ejecutarla de nuevo solo abre el navegador en la instancia existente.

## Compilar desde el código

Requiere Go 1.27 o superior.

```sh
go test ./...
./build.sh            # genera dist/ con los ejecutables de Windows y Linux
go run ./cmd/century-demo
```

Las pruebas de la interfaz se corren con Node: `node --test web/*.test.mjs`.
