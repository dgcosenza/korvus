package korvus

import (
	"github.com/dgcosenza/korvus/pkg/filters"
)

var filter filters.Framework

func init() {
	filter = filters.NewNormalFramework(filters.NewDefaultRegistry())
}
