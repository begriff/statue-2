// test_client.go - A test client for the generated converter server
//
// Usage:
//   go run scripts/test_client.go -server localhost:50053 -service example.PersonProjectorService
//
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
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Proto schema matching the generated service
const protoSchema = `syntax = "proto3";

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
  string address_street = 3;
  string address_city = 4;
}
`

func main() {
	serverAddr := flag.String("server", "localhost:50052", "Server address")
	serviceName := flag.String("service", "example.PersonProjectorService", "Full service name")
	flag.Parse()

	fmt.Println("========================================")
	fmt.Println("Converter Service Test Client")
	fmt.Println("========================================")
	fmt.Printf("Server:  %s\n", *serverAddr)
	fmt.Printf("Service: %s\n", *serviceName)
	fmt.Println()

	// Parse proto to get message descriptors
	inputDesc, outputDesc, err := parseMessages(protoSchema)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse proto: %v\n", err)
		os.Exit(1)
	}

	// Connect to server
	fmt.Println("Connecting to server...")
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
	fmt.Println("  ✓ Connected")
	fmt.Println()

	// Create test input message
	inputMsg := dynamicpb.NewMessage(inputDesc)
	setField(inputMsg, "id", protoreflect.ValueOfInt64(12345))
	setField(inputMsg, "name", protoreflect.ValueOfString("Alice Johnson"))
	setField(inputMsg, "email", protoreflect.ValueOfString("alice@example.com"))

	// Set nested address
	addressDesc := inputDesc.Fields().ByName("address").Message()
	addressMsg := dynamicpb.NewMessage(addressDesc)
	setField(addressMsg, "street", protoreflect.ValueOfString("456 Oak Avenue"))
	setField(addressMsg, "city", protoreflect.ValueOfString("New York"))
	setField(addressMsg, "zip", protoreflect.ValueOfString("10001"))
	setField(addressMsg, "country", protoreflect.ValueOfString("USA"))
	inputMsg.Set(inputDesc.Fields().ByName("address"), protoreflect.ValueOfMessage(addressMsg.ProtoReflect()))

	// Set tags
	tagsList := inputMsg.Mutable(inputDesc.Fields().ByName("tags")).List()
	tagsList.Append(protoreflect.ValueOfString("engineer"))
	tagsList.Append(protoreflect.ValueOfString("team-lead"))

	// Print input
	fmt.Println("Input Message (Person):")
	fmt.Println("----------------------------------------")
	jsonBytes, _ := protojson.MarshalOptions{Indent: "  ", Multiline: true}.Marshal(inputMsg)
	fmt.Println(string(jsonBytes))
	fmt.Println("----------------------------------------")
	fmt.Println()

	// Call the Convert RPC
	outputMsg := dynamicpb.NewMessage(outputDesc)
	method := "/" + *serviceName + "/Convert"
	fmt.Printf("Calling %s...\n", method)

	err = conn.Invoke(ctx, method, inputMsg, outputMsg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "RPC failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("  ✓ RPC succeeded")
	fmt.Println()

	// Print output
	fmt.Println("Output Message (PersonProjected):")
	fmt.Println("----------------------------------------")
	jsonBytes, _ = protojson.MarshalOptions{Indent: "  ", Multiline: true}.Marshal(outputMsg)
	fmt.Println(string(jsonBytes))
	fmt.Println("----------------------------------------")
	fmt.Println()

	fmt.Println("✓ Test completed successfully!")
	fmt.Println()
	fmt.Println("Notice how the server:")
	fmt.Println("  - Extracted id and name directly")
	fmt.Println("  - Flattened address.street -> address_street")
	fmt.Println("  - Flattened address.city -> address_city")
	fmt.Println("  - Dropped email, tags, address.zip, address.country")
}

func parseMessages(protoContent string) (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor, error) {
	resolver := &protocompile.SourceResolver{
		Accessor: protocompile.SourceAccessorFromMap(map[string]string{
			"test.proto": protoContent,
		}),
	}

	compiler := protocompile.Compiler{
		Resolver: resolver,
		Reporter: reporter.NewReporter(
			func(err reporter.ErrorWithPos) error { return err },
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
	inputDesc := fd.Messages().ByName("Person")
	outputDesc := fd.Messages().ByName("PersonProjected")

	if inputDesc == nil || outputDesc == nil {
		return nil, nil, fmt.Errorf("messages not found")
	}

	return inputDesc, outputDesc, nil
}

func setField(msg *dynamicpb.Message, fieldName string, value protoreflect.Value) {
	fd := msg.Descriptor().Fields().ByName(protoreflect.Name(fieldName))
	if fd != nil {
		msg.Set(fd, value)
	}
}
