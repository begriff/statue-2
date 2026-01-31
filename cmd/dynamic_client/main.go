// dynamic_client demonstrates calling dynamically generated gRPC converter servers
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/reporter"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

func main() {
	serverAddr := flag.String("server", "localhost:50052", "Server address")
	service := flag.String("service", "example.PersonConverterService", "Service name to call")
	flag.Parse()

	// Connect to the server
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, err := grpc.DialContext(ctx, *serverAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to connect: %v\n", err)
		os.Exit(1)
	}
	defer conn.Close()

	fmt.Printf("Connected to %s\n", *serverAddr)

	// Proto schemas for testing (must match server)
	protoSchema := `syntax = "proto3";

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
`

	// Parse the proto to get message descriptors
	inputDesc, outputDesc, err := parseMessages(protoSchema, "Person", "PersonProjected")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse proto: %v\n", err)
		os.Exit(1)
	}

	// Create test input message
	inputMsg := dynamicpb.NewMessage(inputDesc)
	setField(inputMsg, "id", protoreflect.ValueOfInt64(123))
	setField(inputMsg, "name", protoreflect.ValueOfString("John Doe"))
	setField(inputMsg, "email", protoreflect.ValueOfString("john@example.com"))

	// Set nested address
	addressDesc := inputDesc.Fields().ByName("address").Message()
	addressMsg := dynamicpb.NewMessage(addressDesc)
	setField(addressMsg, "street", protoreflect.ValueOfString("123 Main St"))
	setField(addressMsg, "city", protoreflect.ValueOfString("San Francisco"))
	setField(addressMsg, "zip", protoreflect.ValueOfString("94102"))
	setField(addressMsg, "country", protoreflect.ValueOfString("USA"))
	inputMsg.Set(inputDesc.Fields().ByName("address"), protoreflect.ValueOfMessage(addressMsg.ProtoReflect()))

	fmt.Println("\n--- Input Message ---")
	jsonBytes, _ := protojson.MarshalOptions{Indent: "  "}.Marshal(inputMsg)
	fmt.Println(string(jsonBytes))

	// Create output message placeholder
	outputMsg := dynamicpb.NewMessage(outputDesc)

	// Call the Convert RPC
	method := "/" + *service + "/Convert"
	fmt.Printf("\nCalling %s...\n", method)

	err = conn.Invoke(ctx, method, inputMsg, outputMsg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "RPC failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("\n--- Output Message ---")
	jsonBytes, _ = protojson.MarshalOptions{Indent: "  "}.Marshal(outputMsg)
	fmt.Println(string(jsonBytes))

	// Also test the PersonProjectionAPI service
	if *service == "example.PersonConverterService" {
		fmt.Println("\n--- Testing PersonProjectionAPI ---")
		testProjectionAPI(conn, inputDesc)
	}
}

func testProjectionAPI(conn *grpc.ClientConn, inputDesc protoreflect.MessageDescriptor) {
	// Proto schema for PersonProjectionAPI (different projected fields)
	protoSchema := `syntax = "proto3";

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
`

	_, outputDesc, err := parseMessages(protoSchema, "Person", "PersonProjected")
	if err != nil {
		fmt.Printf("Failed to parse proto for PersonProjectionAPI: %v\n", err)
		return
	}

	// Create test input
	inputMsg := dynamicpb.NewMessage(inputDesc)
	setField(inputMsg, "id", protoreflect.ValueOfInt64(456))
	setField(inputMsg, "name", protoreflect.ValueOfString("Jane Smith"))
	setField(inputMsg, "email", protoreflect.ValueOfString("jane@example.com"))

	fmt.Println("\nInput:")
	jsonBytes, _ := protojson.MarshalOptions{Indent: "  "}.Marshal(inputMsg)
	fmt.Println(string(jsonBytes))

	outputMsg := dynamicpb.NewMessage(outputDesc)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = conn.Invoke(ctx, "/example.PersonProjectionAPI/Convert", inputMsg, outputMsg)
	if err != nil {
		fmt.Printf("RPC failed: %v\n", err)
		return
	}

	fmt.Println("\nOutput:")
	jsonBytes, _ = protojson.MarshalOptions{Indent: "  "}.Marshal(outputMsg)
	fmt.Println(string(jsonBytes))
}

func parseMessages(protoContent, inputName, outputName string) (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor, error) {
	resolver := &protocompile.SourceResolver{
		Accessor: protocompile.SourceAccessorFromMap(map[string]string{
			"test.proto": protoContent,
		}),
	}

	compiler := protocompile.Compiler{
		Resolver: resolver,
		Reporter: reporter.NewReporter(
			func(err reporter.ErrorWithPos) error {
				return err
			},
			nil,
		),
	}

	files, err := compiler.Compile(context.Background(), "test.proto")
	if err != nil {
		return nil, nil, err
	}

	if len(files) == 0 {
		return nil, nil, fmt.Errorf("no files compiled")
	}

	fd := files[0]
	inputDesc := fd.Messages().ByName(protoreflect.Name(inputName))
	outputDesc := fd.Messages().ByName(protoreflect.Name(outputName))

	if inputDesc == nil {
		return nil, nil, fmt.Errorf("input message %s not found", inputName)
	}
	if outputDesc == nil {
		return nil, nil, fmt.Errorf("output message %s not found", outputName)
	}

	return inputDesc, outputDesc, nil
}

func setField(msg proto.Message, fieldName string, value protoreflect.Value) {
	fd := msg.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(fieldName))
	if fd != nil {
		msg.ProtoReflect().Set(fd, value)
	}
}
