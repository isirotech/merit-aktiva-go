package merit

import (
	"encoding/json"
	"testing"
)

func TestGetTaxes(t *testing.T) {
	skipWithoutCredentials(t)
	taxes, err := testClient.GetTaxes(nil)
	if err != nil {
		t.Error(err)
		return
	}
	j, err := json.MarshalIndent(taxes, "", "  ")
	if err != nil {
		t.Error(err)
		return
	}
	t.Log(string(j))
}

func TestGetTaxByCode(t *testing.T) {
	skipWithoutCredentials(t)
	query := Tax{
		Name: "24% käibemaks",
	}
	tax, err := testClient.GetTaxes(&query)
	if err != nil {
		t.Error(err)
		return
	}
	j, err := json.MarshalIndent(tax, "", "  ")
	if err != nil {
		t.Error(err)
		return
	}
	t.Log(string(j))
	if len(tax) == 0 {
		t.Error("No tax found")
		return
	}
	if len(tax) > 1 {
		t.Error("Multiple taxes found")
		return
	}
}
