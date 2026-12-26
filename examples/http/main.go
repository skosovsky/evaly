package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/adapters/httpjson"
	"github.com/skosovsky/evaly/internal/fixtures"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var zeroCalculationOutput fixtures.CalculationOutput
	var zeroUsage evaly.Usage
	c, e := fixtures.CalculationConfig("http-example", "good", "")
	if e != nil {
		return e
	}
	handler, handlerErr := httpjson.NewHandler(
		fixtures.InputCodec(),
		fixtures.OutputCodec(),
		maxHTTPBytes,
		func(ctx context.Context, i fixtures.Calculation, t httpjson.Trial) (httpjson.Invocation[fixtures.CalculationOutput], error) {
			if t.Fixture != "calculation-v1" || t.Reset != "empty-v1" {
				return httpjson.Invocation[fixtures.CalculationOutput]{
					Evidence: httpjson.EvidenceDelivery{
						Complete: true,
						Reason:   "",
					},
					Output: zeroCalculationOutput,
					Usage:  zeroUsage,
					Events: nil,
				}, evaly.ErrUnsupported
			}
			return httpjson.Invocation[fixtures.CalculationOutput]{
				Output:   fixtures.CalculationOutput{Sum: i.Left + i.Right},
				Usage:    evaly.Usage{Known: true, Units: 1},
				Evidence: httpjson.EvidenceDelivery{Complete: true, Reason: ""}, Events: nil,
			}, ctx.Err()
		},
	)
	if handlerErr != nil {
		return handlerErr
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	c.Target = httpjson.Target[fixtures.Calculation, fixtures.CalculationOutput, *fixtures.Environment]{
		URL: server.URL,
		Client: &http.Client{
			Transport:     server.Client().Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Input:    fixtures.InputCodec(),
		Output:   fixtures.OutputCodec(),
		MaxBytes: maxHTTPBytes,
		Fixture:  "calculation-v1",
		Reset:    "empty-v1",
	}
	result, e := evaly.Run(context.Background(), c)
	if e != nil {
		return e
	}
	fmt.Printf("HTTP trials: %d\n", len(result.Record().Trials))
	return nil
}
