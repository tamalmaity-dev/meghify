package services

import (
	"embed"
	"sort"
)

//go:embed templates/appwrite.yaml templates/supabase.yaml templates/directus.yaml templates/pocketbase.yaml
var templateFS embed.FS

// catalog is the managed-service registry, sorted by kind at init so Kinds()
// is deterministic.
//
// To add a new managed service:
//  1. Add templates/<kind>.yaml and list it in the //go:embed line above.
//  2. Add def_<kind>.go defining <kind>Definition() *Definition.
//  3. Call register(<kind>Definition()) in init() below.
//
// Rendering, routing, secrets, API endpoints, and UI metadata all follow from
// that single Definition.
var catalog []*Definition

var catalogByKind = map[string]*Definition{}

// DefinitionFor returns the registered definition for a kind.
func DefinitionFor(kind string) (*Definition, bool) {
	def, ok := catalogByKind[kind]
	return def, ok
}

func register(def *Definition) {
	catalog = append(catalog, def)
	catalogByKind[def.Kind] = def
}

func init() {
	register(appwriteDefinition())
	register(supabaseDefinition())
	register(directusDefinition())
	register(pocketbaseDefinition())
	sort.Slice(catalog, func(i, j int) bool { return catalog[i].Kind < catalog[j].Kind })
}

// exposedHeaders maps a template service header line ("  <service>:") to the
// container_name its exposed block should carry.
func (d *Definition) exposedHeaders(serviceID string) map[string]string {
	headers := map[string]string{}
	for _, route := range d.Routes {
		headers["  "+route.Service+":"] = ContainerName(serviceID, route.Role)
	}
	return headers
}
