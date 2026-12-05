// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2026 faastic bv

//go:build generate

package tools

import _ "github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs"

// Generate documentation into ../docs from ../templates and ../examples.
//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-dir .. --provider-name faastic
