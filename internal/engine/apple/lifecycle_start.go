package apple

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mostlydev/clawdapus/internal/engine"
)

type resolvedHost struct {
	Name string
	ID   string
	IPv4 netip.Addr
}

func sharedHosts(service PlannedService, started map[string]appleContainer) ([]resolvedHost, error) {
	var hosts []resolvedHost
	for _, name := range service.Dependencies {
		item, ok := started[name]
		if !ok {
			return nil, fmt.Errorf("upstream service %q has not started", name)
		}
		// Ordering-only dependencies can be on disjoint networks.
		for _, network := range service.Networks {
			at := slices.IndexFunc(item.Status.Networks, func(a appleAttachment) bool { return a.Network == network })
			if at < 0 {
				continue
			}
			ip, err := item.Status.Networks[at].ip()
			if err != nil {
				return nil, fmt.Errorf("upstream %q: %w", name, err)
			}
			hosts = append(hosts, resolvedHost{Name: name, ID: item.Configuration.ID, IPv4: ip})
			break
		}
	}
	return hosts, nil
}

func renderHosts(hosts []resolvedHost) string {
	var data strings.Builder
	data.WriteString("127.0.0.1 localhost\n::1 localhost ip6-localhost ip6-loopback\n")
	for _, host := range hosts {
		fmt.Fprintf(&data, "%-15s %s\n", host.IPv4.String(), host.Name)
	}
	return data.String()
}

func (r PodRuntime) startService(ctx context.Context, dir string, state engine.State, service PlannedService, image ResolvedPodImage, started map[string]appleContainer, streams engine.Streams) (appleContainer, error) {
	var zero appleContainer
	hosts, err := sharedHosts(service, started)
	if err != nil {
		return zero, err
	}
	stage := filepath.Join(dir, service.Name)
	if err := os.Mkdir(stage, 0o700); err != nil {
		return zero, err
	}
	hostsFile := filepath.Join(stage, "hosts")
	if strings.ContainsAny(hostsFile, ":\x00") {
		return zero, fmt.Errorf("Apple /etc/hosts source cannot contain a colon")
	}
	if err := writeArtifact(hostsFile, []byte(renderHosts(hosts))); err != nil {
		return zero, err
	}
	if err := os.Chmod(hostsFile, 0o644); err != nil {
		return zero, err
	}

	// The hash binds topology and the selected image to the generation.
	// It deliberately excludes command contents, mount sources and env
	// values. In v1 all services are recreated when applying a new plan.
	fingerprint, err := json.Marshal(struct {
		Generation string
		Artifact   string
		Image      string
		Service    string
		Upstreams  []resolvedHost
	}{state.Pending.ID, state.Pending.ArtifactHash, image.ID, service.Name, hosts})
	if err != nil {
		return zero, err
	}
	digest := sha256.Sum256(fingerprint)
	labels := maps.Clone(service.source.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	// The pod compiler may emit an empty display name for managed services.
	delete(labels, "claw.pod")
	maps.Copy(labels, podLabels(state))
	labels["claw.service"] = service.Name
	stopSeconds := int64(10)
	if stop := service.source.StopGracePeriod; stop != "" {
		duration, _ := time.ParseDuration(stop)
		stopSeconds = int64((duration + time.Second - 1) / time.Second)
	}
	labels[stopTimeLabel] = strconv.FormatInt(stopSeconds, 10)
	if service.driverType != "" {
		labels["claw.type"] = service.driverType
	}
	labels[serviceLabel], labels[generationLabel], labels[specHashLabel] = service.Name, state.Pending.ID, hex.EncodeToString(digest[:])
	args := []string{"create", "--platform", "linux/arm64", "--name", service.ID}
	args = labelArgs(args, labels)
	args = append(args, service.args...)
	args = append(args, "-v", hostsFile+":/etc/hosts:ro")
	for _, file := range service.files {
		source, err := stageFile(stage, file)
		if err != nil {
			return zero, fmt.Errorf("stage read-only compiler mount: %w", err)
		}
		args = append(args, "-v", source+":"+file.target+":ro")
	}
	args = append(args, image.Reference)
	args = append(args, service.command...)
	startCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if _, err := r.checked(startCtx, PodCommand{Args: args, Env: service.env}); err != nil {
		return zero, err
	}
	item, err := r.inspect(startCtx, service.ID)
	if err != nil {
		return zero, err
	}
	if !containsGenerationContainer(state.Pending, item) || !belongsTo(item.Configuration.Labels, state) || item.Configuration.Labels[specHashLabel] != labels[specHashLabel] {
		return zero, fmt.Errorf("started container did not report the expected ownership labels")
	}
	if item.Configuration.Image.Descriptor.Digest != image.ID {
		return zero, fmt.Errorf("Apple image reference changed after compilation; the container was not executed")
	}
	if _, err := r.checked(startCtx, PodCommand{Args: []string{"start", service.ID}}); err != nil {
		return zero, err
	}
	fresh, err := r.inspect(startCtx, service.ID)
	if err != nil {
		return zero, err
	}
	if !sameContainerOwnership(fresh, item, state) || fresh.Configuration.Image.Descriptor.Digest != image.ID {
		return zero, fmt.Errorf("Apple container identity changed during startup")
	}
	item = fresh
	if item.Status.State != "running" {
		return zero, fmt.Errorf("container did not stay running")
	}
	if len(item.Status.Networks) != len(service.Networks) {
		return zero, fmt.Errorf("container reported unexpected network attachments")
	}
	for _, network := range service.Networks {
		at := slices.IndexFunc(item.Status.Networks, func(a appleAttachment) bool { return a.Network == network })
		if at < 0 {
			return zero, fmt.Errorf("container did not attach to expected network %q", network)
		}
		if _, err := item.Status.Networks[at].ip(); err != nil {
			return zero, err
		}
	}
	if service.waitHealthy {
		if err := r.waitForHealth(ctx, service); err != nil {
			return zero, err
		}
	}
	if err := verifyPublications(ctx, service, item, r.Plan.allowProxyVM, streams); err != nil {
		return zero, err
	}
	if r.Verify != nil {
		if err := r.Verify(ctx, service.Name, service.ID); err != nil {
			return zero, fmt.Errorf("post-apply verification: %w", err)
		}
	}
	return item, nil
}

type readinessConfig struct {
	command                  []string
	timeout, interval, grace time.Duration
	retries                  int
}

func parseReadiness(s PlannedService) (readinessConfig, error) {
	c := readinessConfig{timeout: 5 * time.Second, interval: time.Second, retries: 3}
	h := s.source.Healthcheck
	value, exists := s.source.ComposeFields()["healthcheck"]
	if !exists || value == nil {
		return c, nil
	}
	if h == nil {
		return c, fmt.Errorf("Apple healthcheck must be a mapping")
	}
	for key, value := range h.Options {
		switch key {
		case "test":
			continue
		case "disable":
			if _, ok := value.(bool); ok {
				continue
			}
		case "interval", "timeout", "start_period":
			if _, ok := value.(string); ok {
				continue
			}
		case "retries":
			if h.Retries != nil && *h.Retries > 0 && *h.Retries <= 100 {
				continue
			}
		}
		return c, fmt.Errorf("invalid or unsupported Apple healthcheck option %q", key)
	}
	if h.Disabled {
		return c, nil
	}
	if len(h.Test) < 2 {
		return c, fmt.Errorf("Apple healthcheck requires an explicit CMD or CMD-SHELL check")
	}
	words := make([]string, len(h.Test)-1)
	for i, word := range h.Test[1:] {
		if strings.Contains(strings.ReplaceAll(word, "$$", ""), "$") || strings.ContainsRune(word, 0) {
			return c, fmt.Errorf("escape guest dollars in Apple healthchecks as $$")
		}
		words[i] = strings.ReplaceAll(word, "$$", "$")
	}
	switch h.Test[0] {
	case "CMD":
		c.command = words
	case "CMD-SHELL":
		if len(words) != 1 {
			return c, fmt.Errorf("Apple CMD-SHELL healthcheck requires one string")
		}
		c.command = []string{"/bin/sh", "-c", words[0]}
	default:
		return c, fmt.Errorf("unsupported Apple healthcheck test form")
	}
	for _, d := range []struct {
		value string
		dst   *time.Duration
		zero  bool
	}{
		{h.Timeout, &c.timeout, false}, {h.Interval, &c.interval, false}, {h.StartPeriod, &c.grace, true},
	} {
		if d.value == "" {
			continue
		}
		duration, err := time.ParseDuration(d.value)
		if err != nil || duration < 0 || duration > 24*time.Hour || (!d.zero && duration == 0) {
			return c, fmt.Errorf("invalid Apple healthcheck duration")
		}
		*d.dst = duration
	}
	if h.Retries != nil {
		c.retries = *h.Retries
	}
	return c, nil
}

func (c readinessConfig) budget() time.Duration {
	// One extra interval lets the first post-grace attempt begin after a
	// probe that started just inside the grace period.
	return max(15*time.Second, c.grace+time.Duration(c.retries+1)*(c.interval+c.timeout))
}

func (r PodRuntime) waitForHealth(ctx context.Context, service PlannedService) error {
	cfg, err := parseReadiness(service)
	if err != nil || len(cfg.command) == 0 {
		return err
	}
	ready, cancel := context.WithTimeout(ctx, cfg.budget())
	defer cancel()
	graceEnd := time.Now().Add(cfg.grace)
	for failed := 0; failed < cfg.retries; {
		attempt, cancel := context.WithTimeout(ready, cfg.timeout)
		exit, err := r.probe(attempt, service.ID, cfg.command)
		cancel()
		if err == nil && exit == 0 {
			return nil
		}
		if time.Now().After(graceEnd) {
			failed++
		}
		if failed == cfg.retries {
			break
		}
		timer := time.NewTimer(cfg.interval)
		select {
		case <-ready.Done():
			timer.Stop()
			return fmt.Errorf("Apple healthcheck did not pass before its deadline: %w", ready.Err())
		case <-timer.C:
		}
	}
	return fmt.Errorf("Apple healthcheck failed %d attempts", cfg.retries)
}

func verifyPublications(ctx context.Context, service PlannedService, item appleContainer, allowProxyVM bool, streams engine.Streams) error {
	for _, spec := range service.Ports {
		fields := strings.Split(spec, ":")
		host := "127.0.0.1"
		if len(fields) == 3 && fields[0] != "0.0.0.0" {
			host = fields[0]
		}
		port, target := fields[len(fields)-2], fields[len(fields)-1]
		address := net.JoinHostPort(host, port)
		token := service.env["CLLAMA_UI_TOKEN"]
		operatorPort := service.source.Labels["claw.role"] == "proxy" && target == "8081" && token != ""
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		var ok bool
		for attempt := 0; attempt < 3 && probe.Err() == nil; attempt++ {
			if operatorPort {
				ok = probeProxyDashboard(probe, address, token)
			} else {
				ok = probeTCP(probe, address)
			}
			if ok {
				break
			}
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-probe.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
		cancel()
		if ok {
			continue
		}
		if operatorPort && allowProxyVM {
			for _, at := range item.Status.Networks {
				ip, err := at.ip()
				if err != nil {
					continue
				}
				direct := net.JoinHostPort(ip.String(), target)
				directCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				ok = probeProxyDashboard(directCtx, direct, token)
				cancel()
				if ok {
					if streams.Stderr != nil {
						fmt.Fprintf(streams.Stderr, "Apple could not verify the cllama published port %s. The bearer-protected dashboard is reachable directly at http://%s/ from this Mac; Apple VM ports are host-reachable without publication.\n", address, direct)
					}
					break
				}
			}
			if ok {
				continue
			}
		}
		return fmt.Errorf("Apple could not verify published TCP port %s; refusing to substitute the VM address for an explicit bind", address)
	}
	return nil
}

func probeTCP(ctx context.Context, address string) bool {
	dial := net.Dialer{Timeout: 500 * time.Millisecond}
	conn, err := dial.DialContext(ctx, "tcp4", address)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	var b [1]byte
	// Apple can accept the connection while its forwarding path resets.
	// A banner or an established connection surviving a read window counts.
	n, err := conn.Read(b[:])
	var netErr net.Error
	return n != 0 || (errors.As(err, &netErr) && netErr.Timeout())
}

func probeProxyDashboard(ctx context.Context, address, token string) bool {
	transport := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: time.Second}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status := func(bearer string) int {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
		if err != nil {
			return 0
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		response, err := client.Do(req)
		if err != nil {
			return 0
		}
		response.Body.Close()
		return response.StatusCode
	}
	return status("") == http.StatusUnauthorized && status(token) == http.StatusOK
}
