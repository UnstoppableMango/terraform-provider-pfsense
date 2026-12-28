package main

import (
	"context"
	"io"

	"charm.land/log/v2"
	"github.com/pb33f/libopenapi"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"github.com/unmango/go/world"
	"github.com/unstoppablemango/terraform-provider-pfsense/cmd/gen-config/resources"
	"github.com/unstoppablemango/terraform-provider-pfsense/internal/config"
	"gopkg.in/yaml.v3"
)

func GenerateConfig(ctx context.Context, src, dest string) error {
	log := log.FromContext(ctx)
	os := world.FromContext(ctx).Os()

	log.Info("Opening source", "src", src)
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}

	doc, err := libopenapi.NewDocument(data)
	if err != nil {
		return err
	}

	model, err := doc.BuildV3Model()
	if err != nil {
		return err
	}

	log.Info("Generating tf generator config")
	cfg, err := ConfigFor(ctx, &model.Model)
	if err != nil {
		return err
	}

	log.Info("Validating config")
	if err = cfg.Validate(); err != nil {
		return err
	}

	out, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	log.Info("Writing generated config", "dest", dest)
	return os.WriteFile(dest, out, 0o644)
}

func ConfigFor(ctx context.Context, doc *v3.Document) (*config.Config, error) {
	cfg := &config.Config{
		Provider:  config.Provider{Name: "pfsense"},
		Resources: map[string]config.Resource{},
	}
	for name, r := range resources.All {
		at := func(method string) *config.OpenApiSpecLocation {
			return &config.OpenApiSpecLocation{Path: r.Path, Method: method}
		}
		cfg.Resources[name] = config.Resource{
			Create: at("POST"),
			Read:   at("GET"),
			Update: at("PATCH"),
			Delete: at("DELETE"),
			// The resource id is the Key, not the API id (ADR 0004)
			SchemaOptions: config.SchemaOptions{Ignores: []string{"id"}},
		}
	}

	return cfg, nil
}
