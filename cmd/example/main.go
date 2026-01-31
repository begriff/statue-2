package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"statue2/converter"
	"statue2/example"
	"statue2/pb"
)

func main() {
	// Read the proto file content that defines our types
	protoContent, err := os.ReadFile("example/example.proto")
	if err != nil {
		log.Fatalf("Failed to read proto file: %v", err)
	}

	// Connect to the projection service
	conn, err := grpc.NewClient("localhost:50051", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("Failed to connect to projection service: %v", err)
	}
	defer conn.Close()

	client := pb.NewProtoProjectServiceClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Request a projection mapping from the service
	fmt.Println("=== Step 1: Get Projection Mapping from Service ===")
	resp, err := client.Project(ctx, &pb.ProjectRequest{
		ProtoContent: string(protoContent),
		MessageName:  "Person",
		Fields:       []string{"id", "name", "address.street", "address.city"},
	})
	if err != nil {
		log.Fatalf("Failed to get projection: %v", err)
	}

	fmt.Println("Projected Proto Schema:")
	fmt.Println(resp.ProjectedProto)

	fmt.Println("Projection Mapping:")
	for _, fm := range resp.Mapping.FieldMappings {
		fmt.Printf("  %s (field %d) <- %v (fields %v)\n",
			fm.ProjectedFieldName, fm.ProjectedFieldNumber,
			fm.SourcePath, fm.SourceFieldNumbers)
	}

	// Create a converter using the mapping
	fmt.Println("\n=== Step 2: Create Converter from Mapping ===")
	conv := converter.New(resp.Mapping)
	fmt.Printf("Converter ready: %s -> %s\n", conv.SourceMessageName(), conv.ProjectedMessageName())

	// Create some sample Person instances
	fmt.Println("\n=== Step 3: Convert Sample Instances ===")

	people := []*example.Person{
		{
			Id:    1,
			Name:  "Alice Smith",
			Email: "alice@example.com",
			Address: &example.Address{
				Street:  "123 Main St",
				City:    "Boston",
				Zip:     "02101",
				Country: "USA",
			},
			Tags: []string{"engineer", "golang"},
		},
		{
			Id:    2,
			Name:  "Bob Jones",
			Email: "bob@example.com",
			Address: &example.Address{
				Street:  "456 Oak Ave",
				City:    "Seattle",
				Zip:     "98101",
				Country: "USA",
			},
			Tags: []string{"designer", "ui"},
		},
		{
			Id:    3,
			Name:  "Carol White",
			Email: "carol@example.com",
			// No address set - testing nil handling
		},
	}

	for _, person := range people {
		fmt.Printf("\nSource Person: {id: %d, name: %q, email: %q", person.Id, person.Name, person.Email)
		if person.Address != nil {
			fmt.Printf(", address: {street: %q, city: %q, zip: %q}",
				person.Address.Street, person.Address.City, person.Address.Zip)
		}
		fmt.Println("}")

		// Convert using the mapping
		projected, err := conv.Convert(person)
		if err != nil {
			fmt.Printf("  Error: %v\n", err)
			continue
		}

		fmt.Printf("Projected:     {")
		first := true
		for _, fm := range resp.Mapping.FieldMappings {
			if !first {
				fmt.Print(", ")
			}
			first = false
			fmt.Printf("%s: %v", fm.ProjectedFieldName, projected[fm.ProjectedFieldName])
		}
		fmt.Println("}")
	}

	// Also demonstrate ConvertToProtoValues for wire-level access
	fmt.Println("\n=== Step 4: Wire-Level Conversion (by field number) ===")
	protoValues, err := conv.ConvertToProtoValues(people[0])
	if err != nil {
		log.Fatalf("Failed to convert to proto values: %v", err)
	}

	fmt.Println("Proto values:")
	fmt.Println(protoValues)

	fmt.Println("Proto field values for Alice:")
	for _, fm := range resp.Mapping.FieldMappings {
		val := protoValues[fm.ProjectedFieldNumber]
		fmt.Printf("  Field %d (%s): %v\n", fm.ProjectedFieldNumber, fm.ProjectedFieldName, val)
	}

	// Create an actual proto.Message instance using dynamic messages
	fmt.Println("\n=== Step 5: Create Concrete Projected Proto Message ===")
	dynMsg, err := conv.ConvertToDynamicMessage(people[0], resp.ProjectedProto)
	if err != nil {
		log.Fatalf("Failed to create dynamic message: %v", err)
	}

	fmt.Printf("Dynamic message type: %T\n", dynMsg)
	fmt.Printf("Message full name: %s\n", dynMsg.ProtoReflect().Descriptor().FullName())

	// Serialize to bytes (proof it's a real proto message)
	bytes, err := proto.Marshal(dynMsg)
	if err != nil {
		log.Fatalf("Failed to marshal dynamic message: %v", err)
	}
	fmt.Printf("Serialized to %d bytes: %x\n", len(bytes), bytes)

	// Show the fields via reflection
	fmt.Println("Fields in the dynamic message:")
	dynMsg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		fmt.Printf("  %s = %v\n", fd.Name(), v)
		return true
	})
}
