# gRPC Service for ProtoProject

This document describes how to run and use the gRPC service for projecting protobuf message definitions.

## Server

### Starting the Server

```bash
# Build the binary
go build -o protoproject ./main_vibecode.go

# Start on default port (50051)
./protoproject -serve

# Start on a custom port
./protoproject -serve -port 8080
```

The server will print:
```
gRPC server listening on port 50051
```

### Stopping the Server

Press `Ctrl+C` or kill the process:
```bash
# Find and kill the process
lsof -ti:50051 | xargs kill -9
```

## Client

### Running the Test Client

With the server running in another terminal:

```bash
go run ./cmd/client/main.go
```

Expected output:
```
=== Projected Proto ===
syntax = "proto3";

package example;

message PersonProjected {
  int64 id = 1;

  string address_street = 2;

  string address_city = 3;
}
```

### Writing Your Own Client

#### Go Client Example

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    "google.golang.org/grpc"
    "google.golang.org/grpc/credentials/insecure"

    "statue2/pb"
)

func main() {
    // Connect to the server
    conn, err := grpc.NewClient("localhost:50051", 
        grpc.WithTransportCredentials(insecure.NewCredentials()))
    if err != nil {
        log.Fatalf("Failed to connect: %v", err)
    }
    defer conn.Close()

    client := pb.NewProtoProjectServiceClient(conn)

    // Create request
    req := &pb.ProjectRequest{
        ProtoContent: `syntax = "proto3";
package mypackage;

message User {
  int64 id = 1;
  string name = 2;
  string email = 3;
}`,
        MessageName: "User",
        Fields:      []string{"id", "name"},
        PackageName: "projected",  // optional: override package name
    }

    // Call the service
    ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
    defer cancel()

    resp, err := client.Project(ctx, req)
    if err != nil {
        log.Fatalf("Project failed: %v", err)
    }

    fmt.Println(resp.ProjectedProto)
}
```

#### Using grpcurl

You can also test with `grpcurl`:

```bash
# Install grpcurl
brew install grpcurl

# Call the service
grpcurl -plaintext -d '{
  "proto_content": "syntax = \"proto3\";\npackage example;\nmessage Person { int64 id = 1; string name = 2; }",
  "message_name": "Person",
  "fields": ["id"]
}' localhost:50051 protoproject.ProtoProjectService/Project
```

## Service Definition

The service is defined in `service.proto`:

```protobuf
service ProtoProjectService {
  rpc Project(ProjectRequest) returns (ProjectResponse);
}

message ProjectRequest {
  string proto_content = 1;    // The .proto file content as a string
  string message_name = 2;     // Name of the message to project
  repeated string fields = 3;  // Fields to include (e.g., "id", "address.street")
  string package_name = 4;     // Optional: output package name
  string output_suffix = 5;    // Optional: output message name suffix
  bool generate_service = 6;   // If true, generate a converter service definition
  string service_name = 7;     // Optional: custom service name (default: "<Message>ConverterService")
}

message ProjectResponse {
  string projected_proto = 1;  // The generated .proto content
}
```

## Generating a Converter Service

Set `generate_service: true` to output a complete proto with:
- The original message and its dependencies
- The projected message
- A gRPC service definition for converting between them

Example request:
```json
{
  "proto_content": "...",
  "message_name": "Person",
  "fields": ["id", "address.street"],
  "generate_service": true
}
```

Example output:
```protobuf
syntax = "proto3";

package example;

message Person {
  int64 id = 1;
  string name = 2;
  Address address = 3;
}

message Address {
  string street = 1;
  string city = 2;
}

message PersonProjected {
  int64 id = 1;
  string address_street = 2;
}

service PersonConverterService {
  rpc Convert(Person) returns (PersonProjected);
}
```

## Field Path Syntax

Fields support dot notation for nested messages:

| Field Path | Description |
|------------|-------------|
| `id` | Top-level field named "id" |
| `address.street` | "street" field inside "address" message |
| `address.city` | "city" field inside "address" message |

Nested fields are flattened with underscores in the output:
- `address.street` → `address_street`
- `address.city` → `address_city`

## Regenerating Proto Code

If you modify `service.proto`, regenerate the Go code:

```bash
protoc --go_out=pb --go_opt=paths=source_relative \
       --go-grpc_out=pb --go-grpc_opt=paths=source_relative \
       service.proto
```

Requires `protoc`, `protoc-gen-go`, and `protoc-gen-go-grpc`:
```bash
brew install protobuf protoc-gen-go protoc-gen-go-grpc
```
