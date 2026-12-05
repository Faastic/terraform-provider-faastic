// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2026 faastic bv

package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/Faastic/terraform-provider-faastic/internal/provider"
)

var version = "dev" // set by goreleaser: -X main.version={{.Version}}

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers like delve")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/faastic/faastic",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err.Error())
	}
}
