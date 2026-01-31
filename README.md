# ProtoProject

A tool to project/filter protobuf message definitions to include only specified fields.

## Build

```bash
go build -o protoproject ./main_vibecode.go
```

## CLI Usage

```bash
./protoproject -input test_input.proto -output test_output.proto -message Person -fields 'id,address.street,address.city'
```

## gRPC Server Mode

Start the gRPC server:

```bash
./protoproject -serve [-port 50051]
```

The server exposes a `ProtoProjectService` with a `Project` RPC method.

### Service Definition

See `service.proto` for the full service definition. The request takes:
- `proto_content`: The .proto file content as a string
- `message_name`: Name of the message to project
- `fields`: List of fields to include (e.g., "id", "address.street")
- `package_name`: Optional output package name

### Example Client

See `cmd/client/main.go` for an example Go client.

```go
client := pb.NewProtoProjectServiceClient(conn)

req := &pb.ProjectRequest{
    ProtoContent: protoContent,
    MessageName:  "Person",
    Fields:       []string{"id", "address.street", "address.city"},
}

resp, err := client.Project(ctx, req)
fmt.Println(resp.ProjectedProto)
```