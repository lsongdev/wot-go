package main

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/lsongdev/wot-go/td"
)

func main() {
	d := td.New("Example light")
	fields := map[string]any{
		"id": "urn:example:light",
		// This is an offline description example, not a running server.
		"securityDefinitions": map[string]any{
			"public": map[string]string{"scheme": "nosec"},
		},
		"security": "public",
		"properties": map[string]any{
			"power": map[string]any{
				"type": "boolean",
				"forms": []map[string]any{
					{
						"href": "http://localhost:8080/properties/power",
						"op":   []string{"readproperty", "writeproperty"},
					},
				},
			},
		},
	}
	for name, value := range fields {
		if err := d.Set(name, value); err != nil {
			log.Fatal(err)
		}
	}
	if err := d.Validate(); err != nil {
		log.Fatal(err)
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(data))
}
