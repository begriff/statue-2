package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"statue2/pb"
)

func main() {
	// Connect to the gRPC server
	conn, err := grpc.NewClient("localhost:50051", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("Failed to connect: %v", err)
	}
	defer conn.Close()

	client := pb.NewProtoProjectServiceClient(conn)

	// Test proto content
	protoContent := `syntax = "proto3";

package example;

message Address {
  string street = 1;
  string city = 2;
  string zip = 3;
  string country = 4;
}

message Person {
  int64 id = 1;
  string name = 2;
  string email = 3;
  Address address = 4;
  repeated string tags = 5;
}
`

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Test 1: Just project the message (no service)
	fmt.Println("=== Test 1: Projected Message Only ===")
	req1 := &pb.ProjectRequest{
		ProtoContent: protoContent,
		MessageName:  "Person",
		Fields:       []string{"id", "address.street", "address.city"},
	}

	resp1, err := client.Project(ctx, req1)
	if err != nil {
		log.Fatalf("Project failed: %v", err)
	}
	writeProto("output/projected_only.proto", resp1.ProjectedProto)
	printMapping(resp1.Mapping)

	// Test 2: Project with converter service generation
	fmt.Println("\n=== Test 2: With Converter Service ===")
	req2 := &pb.ProjectRequest{
		ProtoContent:    protoContent,
		MessageName:     "Person",
		Fields:          []string{"id", "address.street", "address.city"},
		GenerateService: true,
	}

	resp2, err := client.Project(ctx, req2)
	if err != nil {
		log.Fatalf("Project with service failed: %v", err)
	}
	writeProto("output/with_converter_service.proto", resp2.ProjectedProto)
	printMapping(resp2.Mapping)

	// Test 3: With custom service name
	fmt.Println("\n=== Test 3: Custom Service Name ===")
	req3 := &pb.ProjectRequest{
		ProtoContent:    protoContent,
		MessageName:     "Person",
		Fields:          []string{"id", "name"},
		GenerateService: true,
		ServiceName:     "PersonProjectionAPI",
	}

	resp3, err := client.Project(ctx, req3)
	if err != nil {
		log.Fatalf("Project with custom service name failed: %v", err)
	}
	writeProto("output/custom_service_name.proto", resp3.ProjectedProto)
	printMapping(resp3.Mapping)
}

func writeProto(filename, content string) {
	// Create output directory if needed
	if err := os.MkdirAll("output", 0755); err != nil {
		log.Fatalf("Failed to create output directory: %v", err)
	}

	if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
		log.Fatalf("Failed to write %s: %v", filename, err)
	}
	fmt.Printf("Written to %s\n", filename)
}

func printMapping(mapping *pb.ProjectionMapping) {
	if mapping == nil {
		fmt.Println("No mapping returned")
		return
	}

	fmt.Printf("\nProjection Mapping: %s -> %s\n", mapping.SourceMessageName, mapping.ProjectedMessageName)
	fmt.Println("Field Mappings:")
	for _, fm := range mapping.FieldMappings {
		fmt.Printf("  %s (field %d) <- source path: %v (field numbers: %v)\n",
			fm.ProjectedFieldName,
			fm.ProjectedFieldNumber,
			fm.SourcePath,
			fm.SourceFieldNumbers)
	}
}
