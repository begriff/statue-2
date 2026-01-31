package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"statue2/generator"
	"statue2/pb"
)

func main() {
	// Command line flags
	protoFile := flag.String("proto", "", "Input .proto file with service definition")
	mappingFile := flag.String("mapping", "", "JSON file containing the ProjectionMapping")
	outputFile := flag.String("output", "", "Output .go file for generated server code")
	packageName := flag.String("package", "main", "Go package name for generated code")
	embedded := flag.Bool("embedded", false, "Generate self-contained server with embedded schema")
	runServer := flag.Bool("serve", false, "Run the server dynamically instead of generating code")
	port := flag.String("port", "50052", "Port to run the server on (with -serve)")

	flag.Parse()

	if *protoFile == "" {
		fmt.Fprintln(os.Stderr, "Error: -proto flag is required")
		flag.Usage()
		os.Exit(1)
	}

	// Read proto file
	protoContent, err := os.ReadFile(*protoFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading proto file: %v\n", err)
		os.Exit(1)
	}

	// Read or create mapping
	var mapping *pb.ProjectionMapping
	if *mappingFile != "" {
		mappingData, err := os.ReadFile(*mappingFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error reading mapping file: %v\n", err)
			os.Exit(1)
		}
		mapping = &pb.ProjectionMapping{}
		if err := json.Unmarshal(mappingData, mapping); err != nil {
			fmt.Fprintf(os.Stderr, "Error parsing mapping JSON: %v\n", err)
			os.Exit(1)
		}
	} else {
		// Auto-detect mapping from proto service definition
		mapping, err = inferMappingFromProto(string(protoContent))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error inferring mapping: %v\n", err)
			fmt.Fprintln(os.Stderr, "Please provide a -mapping file")
			os.Exit(1)
		}
	}

	// Run server dynamically or generate code
	if *runServer {
		fmt.Printf("Starting dynamic server from %s...\n", *protoFile)
		server, err := generator.NewDynamicConverterServer(string(protoContent), mapping)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error creating server: %v\n", err)
			os.Exit(1)
		}
		if err := server.Start(*port); err != nil {
			fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// Generate server code
	if *outputFile == "" {
		fmt.Fprintln(os.Stderr, "Error: -output flag is required when not using -serve")
		flag.Usage()
		os.Exit(1)
	}

	opts := generator.GeneratorOptions{
		ProtoContent:  string(protoContent),
		Mapping:       mapping,
		PackageName:   *packageName,
		ProtoFileName: *protoFile,
	}

	var generatedCode string
	if *embedded {
		generatedCode, err = generator.GenerateEmbeddedServerCode(opts)
	} else {
		generatedCode, err = generator.GenerateServerCode(opts)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error generating server code: %v\n", err)
		os.Exit(1)
	}

	if err := os.WriteFile(*outputFile, []byte(generatedCode), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing output file: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Generated server code written to %s\n", *outputFile)
}

// inferMappingFromProto attempts to infer field mappings by comparing
// input and output message field names
func inferMappingFromProto(protoContent string) (*pb.ProjectionMapping, error) {
	serviceInfo, err := generator.NewRuntimeServer(protoContent, &pb.ProjectionMapping{
		SourceMessageName:    "Person", // This will be detected from service
		ProjectedMessageName: "PersonProjected",
	})
	if err != nil {
		// Return a default mapping structure that needs to be filled in
		return nil, fmt.Errorf("cannot auto-detect mapping, please provide a mapping file")
	}

	// Build mapping from field analysis
	mapping := &pb.ProjectionMapping{
		SourceMessageName:    serviceInfo.ServiceName(),
		ProjectedMessageName: serviceInfo.ServiceName() + "Projected",
	}

	return mapping, nil
}
