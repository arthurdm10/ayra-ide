package filedialog

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/godbus/dbus/v5"
)

const (
	portalBus     = "org.freedesktop.portal.Desktop"
	portalPath    = "/org/freedesktop/portal/desktop"
	portalChooser = "org.freedesktop.portal.FileChooser"
	portalRequest = "org.freedesktop.portal.Request"
)

// pickPortal shows req through the XDG desktop portal. Any error other than
// ErrCanceled means that the portal could not ask.
func pickPortal(ctx context.Context, req Request) (string, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", fmt.Errorf("session bus: %w", err)
	}
	defer func() { _ = conn.Close() }()

	// Listen before asking, or a quick answer is lost.
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response")); err != nil {
		return "", fmt.Errorf("desktop portal: %w", err)
	}

	method, options := portalCall(req)
	var handle dbus.ObjectPath
	if err := conn.Object(portalBus, portalPath).
		CallWithContext(ctx, portalChooser+"."+method, 0, "", req.Title, options).Store(&handle); err != nil {
		return "", fmt.Errorf("desktop portal: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			conn.Object(portalBus, handle).Call(portalRequest+".Close", dbus.FlagNoReplyExpected)
			return "", ctx.Err()
		case sig, ok := <-signals:
			if !ok {
				return "", errors.New("desktop portal: session bus closed")
			}
			if sig.Path == handle && sig.Name == portalRequest+".Response" {
				return portalAnswer(sig.Body)
			}
		}
	}
}

// portalCall returns the FileChooser method that shows req, and its options.
func portalCall(req Request) (method string, options map[string]dbus.Variant) {
	options = map[string]dbus.Variant{}
	if req.Dir != "" {
		options["current_folder"] = dbus.MakeVariant(append([]byte(req.Dir), 0))
	}
	if req.Mode == SaveFile {
		if req.Name != "" {
			options["current_name"] = dbus.MakeVariant(req.Name)
		}
		return "SaveFile", options
	}
	if req.Mode == OpenFolder {
		options["directory"] = dbus.MakeVariant(true)
	}
	return "OpenFile", options
}

// portalAnswer reads the path out of a Response signal: a status, then results
// whose "uris" holds the choice.
func portalAnswer(body []any) (string, error) {
	var status uint32
	var results map[string]dbus.Variant
	if err := dbus.Store(body, &status, &results); err != nil {
		return "", fmt.Errorf("desktop portal: %w", err)
	}
	switch status {
	case 0:
	case 1:
		return "", ErrCanceled
	default:
		return "", errors.New("desktop portal: the file dialog failed")
	}
	uris, _ := results["uris"].Value().([]string)
	if len(uris) == 0 {
		return "", ErrCanceled
	}
	u, err := url.Parse(uris[0])
	if err != nil {
		return "", fmt.Errorf("desktop portal: %w", err)
	}
	if u.Scheme != "file" || u.Path == "" {
		return "", fmt.Errorf("desktop portal: %q is not a local file", uris[0])
	}
	return u.Path, nil
}
