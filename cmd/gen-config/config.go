package main

import (
	"context"

	"charm.land/log/v2"
	"github.com/unmango/go/world"
	"github.com/unstoppablemango/terraform-provider-pfsense/cmd/gen-config/resources"
	"github.com/unstoppablemango/terraform-provider-pfsense/internal/config"
	"gopkg.in/yaml.v3"
)

func GenerateConfig(ctx context.Context, src, dest string) error {
	log := log.FromContext(ctx)

	log.Info("Deriving resources", "src", src)
	derived, unkeyed, err := resources.Read(src)
	if err != nil {
		return err
	}
	for _, model := range unkeyed {
		log.Warn("Not generated: no Key and no field for a Marker", "model", model)
	}

	log.Info("Generating tf generator config", "resources", len(derived))
	cfg := ConfigFor(derived)
	if err = cfg.Validate(); err != nil {
		return err
	}

	out, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	log.Info("Writing generated config", "dest", dest)
	return world.FromContext(ctx).Os().WriteFile(dest, out, 0o644)
}

func ConfigFor(derived []resources.Resource) *config.Config {
	cfg := &config.Config{
		Provider:  config.Provider{Name: "pfsense"},
		Resources: map[string]config.Resource{},
	}
	for _, r := range derived {
		at := func(method string) *config.OpenApiSpecLocation {
			return &config.OpenApiSpecLocation{Path: r.Path, Method: method}
		}
		res := config.Resource{
			Create: at("POST"),
			Read:   at("GET"),
			Update: at("PATCH"),
			Delete: at("DELETE"),
			// The resource id is the Key, not the API id (ADR 0004)
			SchemaOptions: config.SchemaOptions{Ignores: append([]string{"id"}, r.Children...)},
		}
		if r.Singleton {
			res.Create, res.Delete = at("PATCH"), nil
		}
		cfg.Resources[r.Name] = res
	}
	return cfg
}
