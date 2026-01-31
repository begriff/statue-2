// dynamic_server demonstrates running dynamically generated gRPC converter servers
package main

import (
	"flag"
	"fmt"
	"os"

	"statue2/generator"
	"statue2/pb"
)

func main() {
	port := flag.String("port", "50052", "Port to run the server on")
	flag.Parse()

	// Example 1: with_converter_service.proto
	// This service converts Person -> PersonProjected (with flattened address fields)
	withConverterProto := `syntax = "proto3";

package example;

message Person {
  int64 id = 1;
  string name = 2;
  string email = 3;
  Address address = 4;
  repeated string tags = 5;
}

message Address {
  string street = 1;
  string city = 2;
  string zip = 3;
  string country = 4;
}

message PersonProjected {
  int64 id = 1;
  string address_street = 2;
  string address_city = 3;
}

service PersonConverterService {
  rpc Convert ( Person ) returns ( PersonProjected );
}
`

	// Mapping for with_converter_service
	withConverterMapping := &pb.ProjectionMapping{
		SourceMessageName:    "Person",
		ProjectedMessageName: "PersonProjected",
		FieldMappings: []*pb.FieldMapping{
			{
				ProjectedFieldName:   "id",
				ProjectedFieldNumber: 1,
				SourcePath:           []string{"id"},
				SourceFieldNumbers:   []int32{1},
			},
			{
				ProjectedFieldName:   "address_street",
				ProjectedFieldNumber: 2,
				SourcePath:           []string{"address", "street"},
				SourceFieldNumbers:   []int32{4, 1},
			},
			{
				ProjectedFieldName:   "address_city",
				ProjectedFieldNumber: 3,
				SourcePath:           []string{"address", "city"},
				SourceFieldNumbers:   []int32{4, 2},
			},
		},
	}

	// Example 2: custom_service_name.proto
	// This service converts Person -> PersonProjected (id and name only)
	customServiceProto := `syntax = "proto3";

package example;

message Person {
  int64 id = 1;
  string name = 2;
  string email = 3;
  Address address = 4;
  repeated string tags = 5;
}

message Address {
  string street = 1;
  string city = 2;
  string zip = 3;
  string country = 4;
}

message PersonProjected {
  int64 id = 1;
  string name = 2;
}

service PersonProjectionAPI {
  rpc Convert ( Person ) returns ( PersonProjected );
}
`

	// Mapping for custom_service_name
	customServiceMapping := &pb.ProjectionMapping{
		SourceMessageName:    "Person",
		ProjectedMessageName: "PersonProjected",
		FieldMappings: []*pb.FieldMapping{
			{
				ProjectedFieldName:   "id",
				ProjectedFieldNumber: 1,
				SourcePath:           []string{"id"},
				SourceFieldNumbers:   []int32{1},
			},
			{
				ProjectedFieldName:   "name",
				ProjectedFieldNumber: 2,
				SourcePath:           []string{"name"},
				SourceFieldNumbers:   []int32{2},
			},
		},
	}

	// Create a multi-service server
	multiServer := generator.NewMultiServiceServer()

	// Add both services
	if err := multiServer.AddService(withConverterProto, withConverterMapping); err != nil {
		fmt.Fprintf(os.Stderr, "Error adding PersonConverterService: %v\n", err)
		os.Exit(1)
	}

	if err := multiServer.AddService(customServiceProto, customServiceMapping); err != nil {
		fmt.Fprintf(os.Stderr, "Error adding PersonProjectionAPI: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Starting multi-service dynamic gRPC server...")
	fmt.Println("Services:")
	for _, srv := range multiServer.GetServices() {
		fmt.Printf("  - %s (Convert: %s -> %s)\n",
			srv.FullServiceName(),
			srv.GetInputMessageDescriptor().Name(),
			srv.GetOutputMessageDescriptor().Name())
	}
	fmt.Println()

	if err := multiServer.Start(*port); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
}
