package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

// ServiceRouteOptions carries the per-service proxy options from the
// Domains settings (gzip compression, search indexing, www redirect,
// protocol/TLS).
type ServiceRouteOptions struct {
	Gzip           bool
	SearchIndexing bool
	WWWRedirect    string
	// TLSEnabled publishes HTTPS routers (Let's Encrypt); false serves the
	// plain-HTTP routers only (domain dialog protocol = http).
	TLSEnabled bool
	// RedirectHTTPS makes the plain-HTTP routers redirect to HTTPS
	// (routing-only toggle in the Domains tab, like application domains).
	RedirectHTTPS bool
}

// ServiceDynamicConfigYAML renders Traefik file-provider routing for a
// managed one-click service. Every route gets its own load-balancer service
// and HTTP/HTTPS router pair; longer path prefixes win in Traefik's rule
// priority, so Appwrite's /v1/realtime reaches realtime while /v1 reaches the
// API and / reaches the console. Shared middlewares mirror application
// domains: gzip compression, the robots header when indexing is off, and
// the www/apex redirect when configured.
func ServiceDynamicConfigYAML(serviceID, host string, routes []services.Route, certResolver bool, opts ServiceRouteOptions) string {
	slug := "svc-" + sanitizeName(serviceID)
	out := &strings.Builder{}
	out.WriteString("# Dynamic routing for service " + serviceID + ", managed by meghify.\n")
	host = strings.ToLower(strings.TrimSpace(strings.SplitN(host, ":", 2)[0]))
	if host == "" || len(routes) == 0 {
		return out.String()
	}
	canonical, alternate := WWWRedirectHosts(host, opts.WWWRedirect)

	var middlewares []string
	var middlewareDefs strings.Builder
	if opts.Gzip {
		middlewares = append(middlewares, slug+"-gzip")
		middlewareDefs.WriteString("    " + slug + "-gzip:\n      compress: {}\n")
	}
	if !opts.SearchIndexing {
		middlewares = append(middlewares, slug+"-robots")
		middlewareDefs.WriteString("    " + slug + "-robots:\n      headers:\n        customResponseHeaders:\n          X-Robots-Tag: none\n")
	}
	if alternate != "" {
		middlewares = append(middlewares, slug+"-www")
		middlewareDefs.WriteString("    " + slug + "-www:\n      redirectRegex:\n" +
			"        regex: " + yamlString("^https?://"+regexp.QuoteMeta(alternate)+"(.*)") + "\n" +
			"        replacement: " + yamlString("https://"+canonical+"$1") + "\n" +
			"        permanent: true\n")
	}
	// Plain-HTTP requests redirect to HTTPS (before other middlewares) when
	// the service publishes TLS and the redirect toggle is on.
	var httpMiddlewares []string
	if opts.TLSEnabled && opts.RedirectHTTPS {
		httpMiddlewares = append(httpMiddlewares, slug+"-redirect-https")
		middlewareDefs.WriteString("    " + slug + "-redirect-https:\n      redirectScheme:\n" +
			"        scheme: https\n        permanent: true\n")
	}
	// Per-route root redirects (e.g. PocketBase "/" -> "/_"): bare-root
	// requests bounce to the dashboard path instead of the container's
	// API-style 404. The regex anchors to the exact root (optional query
	// only) — a loose "/(.*)" capture also matches the target "/_/…"
	// path and loops forever appending the dashboard prefix.
	rootRedirects := map[int]string{}
	for i, route := range routes {
		if route.RedirectTo == "" || route.ContainerName == "" || route.Port <= 0 {
			continue
		}
		name := fmt.Sprintf("%s-%d-root-redirect", slug, i)
		rootRedirects[i] = name
		middlewareDefs.WriteString("    " + name + ":\n      redirectRegex:\n" +
			"        regex: " + yamlString("^https?://"+regexp.QuoteMeta(canonical)+"/?(\\?.*)?$") + "\n" +
			"        replacement: " + yamlString("https://"+canonical+route.RedirectTo+"$1") + "\n" +
			"        permanent: true\n")
	}
	writeMiddlewares := func(routeIndex int, plainHTTP bool) {
		names := make([]string, 0, len(middlewares)+2)
		if plainHTTP {
			names = append(names, httpMiddlewares...)
		}
		names = append(names, middlewares...)
		if redirect, ok := rootRedirects[routeIndex]; ok {
			names = append(names, redirect)
		}
		if len(names) == 0 {
			return
		}
		out.WriteString("      middlewares:\n")
		for _, name := range names {
			out.WriteString("        - " + name + "\n")
		}
	}

	out.WriteString("http:\n")
	if middlewareDefs.Len() > 0 {
		out.WriteString("  middlewares:\n")
		out.WriteString(middlewareDefs.String())
	}
	out.WriteString("  routers:\n")
	for i, route := range routes {
		if route.ContainerName == "" || route.Port <= 0 {
			continue
		}
		rule := "Host(`" + canonical + "`)"
		if alternate != "" {
			rule = "(Host(`" + canonical + "`) || Host(`" + alternate + "`))"
		}
		if prefix := strings.TrimSpace(route.PathPrefix); prefix != "" && prefix != "/" {
			rule += " && PathPrefix(`" + prefix + "`)"
		}
		key := fmt.Sprintf("%s-%d", slug, i)
		if opts.TLSEnabled {
			out.WriteString("    https-" + key + ":\n")
			out.WriteString("      entryPoints:\n        - https\n")
			out.WriteString("      rule: " + yamlString(rule) + "\n")
			out.WriteString("      service: " + key + "\n")
			writeMiddlewares(i, false)
			if certResolver {
				out.WriteString("      tls:\n        certResolver: letsencrypt\n")
			} else {
				out.WriteString("      tls: {}\n")
			}
		}
		out.WriteString("    http-" + key + ":\n")
		out.WriteString("      entryPoints:\n        - http\n")
		out.WriteString("      rule: " + yamlString(rule) + "\n")
		out.WriteString("      service: " + key + "\n")
		writeMiddlewares(i, true)
	}
	out.WriteString("  services:\n")
	for i, route := range routes {
		if route.ContainerName == "" || route.Port <= 0 {
			continue
		}
		key := fmt.Sprintf("%s-%d", slug, i)
		backend := "http://" + route.ContainerName + ":" + fmt.Sprint(route.Port)
		out.WriteString("    " + key + ":\n")
		out.WriteString("      loadBalancer:\n        passHostHeader: true\n        servers:\n")
		out.WriteString("          - url: " + yamlString(backend) + "\n")
	}
	return out.String()
}

// ServiceRoutes pushes one managed service's public routing into the running
// proxy on its node. An empty host clears the routes. Like S3 routing, it
// provisions the proxy on demand for a node that only hosts this service.
func (p *Pipeline) ServiceRoutes(ctx context.Context, nodeID, serviceID, host string, routes []services.Route) error {
	emptyHost := strings.TrimSpace(host) == ""
	if p.proxyImage == "" {
		if emptyHost {
			return nil
		}
		return errors.New("reverse proxy is not configured on this panel (proxy image is empty); public service routing is unavailable")
	}
	target := p.forNode(ctx, nodeID)
	if target.clientErr != nil {
		return target.clientErr
	}
	if target.client == nil {
		return errors.New("no docker engine is configured for the target node")
	}
	fileName := "svc-" + serviceID + ".yml"
	if emptyHost {
		proxy, err := target.client.ContainerByName(ctx, "proxy")
		if err != nil {
			return err
		}
		if proxy == nil {
			return nil
		}
		content := ServiceDynamicConfigYAML(serviceID, "", nil, p.ACMEEmail(ctx) != "", ServiceRouteOptions{})
		return target.client.CopyToContainer(ctx, proxy.ID, proxyDynDir+"/", tarEntry(fileName, 0o644, content))
	}
	if err := target.client.EnsureVolume(ctx, proxyCfgVolume); err != nil {
		return err
	}
	proxy, err := target.client.ContainerByName(ctx, "proxy")
	if err != nil {
		return err
	}
	if proxy == nil {
		if err := target.ensureProxy(ctx, io.Discard); err != nil {
			return err
		}
		proxy, err = target.client.ContainerByName(ctx, "proxy")
		if err != nil {
			return err
		}
		if proxy == nil {
			return errors.New("the proxy container is missing")
		}
	}
	content := ServiceDynamicConfigYAML(serviceID, host, routes, p.ACMEEmail(ctx) != "", p.serviceRouteOptions(ctx, serviceID))
	return target.client.CopyToContainer(ctx, proxy.ID, proxyDynDir+"/", tarEntry(fileName, 0o644, content))
}

// ClearServiceRoutes removes a managed service's public routing file.
func (p *Pipeline) ClearServiceRoutes(ctx context.Context, nodeID, serviceID string) error {
	return p.ServiceRoutes(ctx, nodeID, serviceID, "", nil)
}

// serviceRouteOptions loads the row's proxy options for routing renders.
// Defaults (gzip + indexing on) apply when the row cannot be read, matching
// the column defaults for rows created before the options existed.
func (p *Pipeline) serviceRouteOptions(ctx context.Context, serviceID string) ServiceRouteOptions {
	opts := ServiceRouteOptions{Gzip: true, SearchIndexing: true, TLSEnabled: true, RedirectHTTPS: true}
	if p.store == nil {
		return opts
	}
	service, err := p.store.Resources.ServiceByID(ctx, serviceID)
	if err != nil || service == nil {
		return opts
	}
	return ServiceRouteOptions{
		Gzip:           service.GzipEnabled,
		SearchIndexing: service.SearchIndexing,
		WWWRedirect:    service.WWWRedirect,
		TLSEnabled:     service.TlsEnabled,
		RedirectHTTPS:  service.RedirectHTTPS,
	}
}

// ManagedServiceRoutes applies the current host and route list from a service
// row; handlers use it after create/edit and boot reconciliation.
func (p *Pipeline) ManagedServiceRoutes(ctx context.Context, service *db.Service) error {
	if service == nil || !services.IsManaged(service.Kind) {
		return nil
	}
	return p.ServiceRoutes(ctx, service.NodeID, service.ID, service.EndpointHost, services.ExposedRoutes(service.Kind, service.ID))
}

// reconcileManagedRoutes rewrites every managed service's route file from the
// database at boot. Never fatal; failures are logged.
func (p *Pipeline) reconcileManagedRoutes(ctx context.Context, logf func(msg string, args ...any)) {
	if p.store == nil || p.proxyImage == "" {
		return
	}
	list, err := p.store.Resources.ListServices(ctx)
	if err != nil {
		logf("proxy route reconcile could not list services", "error", err)
		return
	}
	for _, service := range list {
		if service == nil || !services.IsManaged(service.Kind) || strings.TrimSpace(service.EndpointHost) == "" {
			continue
		}
		if err := p.ManagedServiceRoutes(ctx, service); err != nil {
			logf("proxy route reconcile failed for service", "service", service.ID, "error", err)
		}
	}
}
