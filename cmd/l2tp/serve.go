package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/l2tp-server/internal/runtime"
)

func serveConfigPath(args []string, output io.Writer) (string, error) {
	flags := flag.NewFlagSet("l2tp", flag.ContinueOnError)
	flags.SetOutput(output)
	path := flags.String("config", "", "path to the JSON server configuration")
	flags.Usage = func() {
		fmt.Fprint(output, usage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if *path == "" || flags.NArg() != 0 {
		return "", errors.New("specify -config FILE without positional arguments")
	}
	return *path, nil
}

func runServe(args []string, output io.Writer) error {
	path, err := serveConfigPath(args, output)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGHUP)
	defer signal.Stop(reload)
	return serve(ctx, reload, path, output)
}

const maxConfigBytes = 4 << 20

// Read through the opened descriptor and cap the read as well as Stat, so file
// growth between validation and reading cannot bypass the size limit.
func readConfig(path string, warnings io.Writer) ([]byte, error) {
	// A misconfigured path can point to a FIFO with no writer. Open without
	// waiting so we can reject it after checking the opened file's type.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("l2tp: config must be a regular file")
	}
	if info.Size() > maxConfigBytes {
		return nil, errors.New("l2tp: config exceeds 4 MiB size limit")
	}
	if info.Mode().Perm()&0077 != 0 {
		fmt.Fprintf(warnings, "l2tp: security warning: config %q permissions %04o expose credentials; set permissions to 0600\n", path, info.Mode().Perm())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfigBytes {
		return nil, errors.New("l2tp: config exceeds 4 MiB size limit")
	}
	return data, nil
}

func serve(ctx context.Context, reload <-chan os.Signal, path string, output io.Writer) (err error) {
	config, err := readConfig(path, output)
	if err != nil {
		return err
	}
	core := runtime.NewCore()
	if err := core.StartServer(config); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, core.Stop()) }()

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := core.HealthError(); err != nil {
				return err
			}
		case <-reload:
			if err := reloadPolicy(core, path); err != nil {
				fmt.Fprintln(output, "l2tp: reload rejected:", err)
			} else {
				fmt.Fprintln(output, "l2tp: policy reloaded")
			}
		}
	}
}

func reloadPolicy(core *runtime.Core, path string) error {
	config, err := readConfig(path, os.Stderr)
	if err != nil {
		return err
	}
	update, err := core.PreparePolicy(config)
	if err != nil {
		return err
	}
	defer update.Abort()
	return update.Commit()
}
