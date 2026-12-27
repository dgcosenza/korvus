package korvus

import (
	"os"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-api/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
)

func TestMain(m *testing.M) {
	if err := apiextensions.AddToScheme(clientgoscheme.Scheme); err != nil {
		panic(err)
	}
	if err := apiextensionsv1.AddToScheme(clientgoscheme.Scheme); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
