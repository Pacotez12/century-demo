package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/Pacotez12/century-demo/internal/server"
	"github.com/Pacotez12/century-demo/web"
)

var version = "dev"

func main() {
	port := flag.Int("port", 18765, "puerto local")
	noBrowser := flag.Bool("no-browser", false, "no abrir el navegador")
	flag.Parse()
	address := fmt.Sprintf("127.0.0.1:%d", *port)

	switch serverStatus := server.CheckPort(address); serverStatus {
	case server.PortOccupiedByCenturyDemo:
		if !*noBrowser {
			_ = openBrowser("http://" + address + "/")
		}
		return
	case server.PortOccupiedByOther:
		fmt.Fprintf(os.Stderr, "El puerto %d está en uso por otro programa. Cerralo o usá -port.\n", *port)
		os.Exit(1)
	}

	listener, err := net.Listen("tcp", address)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No pude escuchar en %s: %v\n", address, err)
		os.Exit(1)
	}
	if !*noBrowser {
		_ = openBrowser("http://" + address + "/")
	}
	shutdown := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	mux := http.NewServeMux()
	mux.Handle("/", server.NewHandlerWithOptions(server.HandlerOptions{Version: version, Index: web.IndexHTML, Shutdown: shutdown}))
	static := http.FileServerFS(web.Files)
	for _, name := range []string{"/app.js", "/i18n.js", "/logic.js"} {
		mux.Handle(name, static)
	}
	httpServer := &http.Server{Handler: mux}
	go func() {
		<-signals
		close(shutdown)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}()
	err = httpServer.Serve(listener)
	if err != nil {
		if err == http.ErrServerClosed {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func openBrowser(url string) error {
	var command string
	var args []string
	switch runtime.GOOS {
	case "windows":
		command, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	case "darwin":
		command, args = "open", []string{url}
	default:
		command, args = "xdg-open", []string{url}
	}
	return exec.Command(command, args...).Start()
}
