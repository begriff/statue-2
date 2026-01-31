package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/reporter"
	"github.com/jhump/protoreflect/v2/protoprint"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	"statue2/pb"
)

// FieldMappingInfo holds information about how a projected field maps to the source
type FieldMappingInfo struct {
	ProjectedFieldName   string
	ProjectedFieldNumber int32
	SourcePath           []string
	SourceFieldNumbers   []int32
}

// ProjectionResult contains the projected descriptor and the field mappings
type ProjectionResult struct {
	Descriptor    *descriptorpb.DescriptorProto
	FieldMappings []FieldMappingInfo
}

// ProjectDescriptor takes a DescriptorProto and a list of field paths (projection),
// and returns a new DescriptorProto containing only the specified fields, flattened,
// along with mapping information for converting instances.
//
// Field paths can use dot notation for nested fields, e.g., "address.street".
// When flattening, nested fields are brought up to the top level with underscored names.
func ProjectDescriptor(
	desc *descriptorpb.DescriptorProto,
	projection []string,
	nestedTypes map[string]*descriptorpb.DescriptorProto, // map of message type name -> descriptor
) *ProjectionResult {
	if desc == nil {
		return nil
	}

	// Build a lookup map for the original fields by name
	fieldsByName := make(map[string]*descriptorpb.FieldDescriptorProto)
	for _, field := range desc.GetField() {
		fieldsByName[field.GetName()] = field
	}

	// Build a lookup for nested types within this descriptor
	localNestedTypes := make(map[string]*descriptorpb.DescriptorProto)
	for _, nested := range desc.GetNestedType() {
		localNestedTypes[nested.GetName()] = nested
	}

	// Merge with provided nested types
	if nestedTypes == nil {
		nestedTypes = make(map[string]*descriptorpb.DescriptorProto)
	}
	for k, v := range localNestedTypes {
		nestedTypes[k] = v
	}

	result := &descriptorpb.DescriptorProto{
		Name: proto.String(desc.GetName() + "Projected"),
	}

	var mappings []FieldMappingInfo
	fieldNumber := int32(1)
	usedFields := make(map[string]bool)

	for _, path := range projection {
		parts := strings.SplitN(path, ".", 2)
		topLevelField := parts[0]

		field, exists := fieldsByName[topLevelField]
		if !exists {
			continue
		}

		if len(parts) == 1 {
			// Simple field - just copy it
			if usedFields[topLevelField] {
				continue
			}
			usedFields[topLevelField] = true

			newField := cloneField(field)
			newField.Number = proto.Int32(fieldNumber)

			// Record the mapping
			mappings = append(mappings, FieldMappingInfo{
				ProjectedFieldName:   topLevelField,
				ProjectedFieldNumber: fieldNumber,
				SourcePath:           []string{topLevelField},
				SourceFieldNumbers:   []int32{field.GetNumber()},
			})

			fieldNumber++
			result.Field = append(result.Field, newField)
		} else {
			// Nested field path - need to flatten
			nestedPath := parts[1]
			flattenResult := flattenNestedField(field, nestedPath, nestedTypes, &fieldNumber)
			for _, fr := range flattenResult {
				// Create unique name by combining parent and child field names
				flatName := topLevelField + "_" + strings.ReplaceAll(fr.Field.GetName(), ".", "_")
				if usedFields[flatName] {
					continue
				}
				usedFields[flatName] = true
				fr.Field.Name = proto.String(flatName)
				result.Field = append(result.Field, fr.Field)

				// Build full source path and field numbers
				fullSourcePath := append([]string{topLevelField}, fr.SourcePath...)
				fullSourceNumbers := append([]int32{field.GetNumber()}, fr.SourceFieldNumbers...)

				mappings = append(mappings, FieldMappingInfo{
					ProjectedFieldName:   flatName,
					ProjectedFieldNumber: fr.ProjectedNumber,
					SourcePath:           fullSourcePath,
					SourceFieldNumbers:   fullSourceNumbers,
				})
			}
		}
	}

	return &ProjectionResult{
		Descriptor:    result,
		FieldMappings: mappings,
	}
}

// FlattenedFieldResult holds a flattened field and its source mapping info
type FlattenedFieldResult struct {
	Field              *descriptorpb.FieldDescriptorProto
	ProjectedNumber    int32
	SourcePath         []string // path within this nested structure
	SourceFieldNumbers []int32  // field numbers along the path
}

// flattenNestedField resolves a nested field path and returns flattened field descriptors with mapping info
func flattenNestedField(
	parentField *descriptorpb.FieldDescriptorProto,
	nestedPath string,
	nestedTypes map[string]*descriptorpb.DescriptorProto,
	fieldNumber *int32,
) []FlattenedFieldResult {
	// Get the type name of the nested message
	typeName := parentField.GetTypeName()
	// Remove leading dots from fully qualified names
	typeName = strings.TrimPrefix(typeName, ".")
	// Get just the message name (last part)
	parts := strings.Split(typeName, ".")
	msgName := parts[len(parts)-1]

	nestedDesc, exists := nestedTypes[msgName]
	if !exists {
		return nil
	}

	// Build field lookup for nested message
	nestedFieldsByName := make(map[string]*descriptorpb.FieldDescriptorProto)
	for _, f := range nestedDesc.GetField() {
		nestedFieldsByName[f.GetName()] = f
	}

	pathParts := strings.SplitN(nestedPath, ".", 2)
	targetField := pathParts[0]

	field, exists := nestedFieldsByName[targetField]
	if !exists {
		return nil
	}

	if len(pathParts) == 1 {
		// Terminal field
		newField := cloneField(field)
		projNum := *fieldNumber
		newField.Number = proto.Int32(projNum)
		*fieldNumber++
		return []FlattenedFieldResult{
			{
				Field:              newField,
				ProjectedNumber:    projNum,
				SourcePath:         []string{targetField},
				SourceFieldNumbers: []int32{field.GetNumber()},
			},
		}
	}

	// Recurse deeper
	results := flattenNestedField(field, pathParts[1], nestedTypes, fieldNumber)
	// Prepend current field to each result's path
	for i := range results {
		results[i].SourcePath = append([]string{targetField}, results[i].SourcePath...)
		results[i].SourceFieldNumbers = append([]int32{field.GetNumber()}, results[i].SourceFieldNumbers...)
	}
	return results
}

// cloneField creates a deep copy of a FieldDescriptorProto
func cloneField(field *descriptorpb.FieldDescriptorProto) *descriptorpb.FieldDescriptorProto {
	return proto.Clone(field).(*descriptorpb.FieldDescriptorProto)
}

// parseProtoFile parses a .proto file and returns the compiled file descriptor
func parseProtoFile(inputPath string) (protoreflect.FileDescriptor, error) {
	dir := filepath.Dir(inputPath)
	filename := filepath.Base(inputPath)

	compiler := protocompile.Compiler{
		Resolver: &protocompile.SourceResolver{
			ImportPaths: []string{dir},
		},
		Reporter: reporter.NewReporter(
			func(err reporter.ErrorWithPos) error {
				return err
			},
			nil,
		),
	}

	files, err := compiler.Compile(context.Background(), filename)
	if err != nil {
		return nil, fmt.Errorf("failed to compile proto: %w", err)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no files compiled")
	}

	return files[0], nil
}

// fileDescriptorToProto converts a rich FileDescriptor to FileDescriptorProto
func fileDescriptorToProto(fd protoreflect.FileDescriptor) *descriptorpb.FileDescriptorProto {
	fdp := &descriptorpb.FileDescriptorProto{
		Name:   proto.String(string(fd.Path())),
		Syntax: proto.String(fd.Syntax().String()),
	}

	if fd.Package() != "" {
		fdp.Package = proto.String(string(fd.Package()))
	}

	// Convert messages
	for i := range fd.Messages().Len() {
		fdp.MessageType = append(fdp.MessageType, messageDescriptorToProto(fd.Messages().Get(i)))
	}

	return fdp
}

// messageDescriptorToProto converts a rich MessageDescriptor to DescriptorProto
func messageDescriptorToProto(md protoreflect.MessageDescriptor) *descriptorpb.DescriptorProto {
	dp := &descriptorpb.DescriptorProto{
		Name: proto.String(string(md.Name())),
	}

	// Convert fields
	for i := range md.Fields().Len() {
		dp.Field = append(dp.Field, fieldDescriptorToProto(md.Fields().Get(i)))
	}

	// Convert nested types
	for i := range md.Messages().Len() {
		dp.NestedType = append(dp.NestedType, messageDescriptorToProto(md.Messages().Get(i)))
	}

	return dp
}

// fieldDescriptorToProto converts a rich FieldDescriptor to FieldDescriptorProto
func fieldDescriptorToProto(fd protoreflect.FieldDescriptor) *descriptorpb.FieldDescriptorProto {
	fdp := &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(string(fd.Name())),
		Number: proto.Int32(int32(fd.Number())),
		Type:   protoKindToType(fd.Kind()).Enum(),
	}

	if fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind {
		fdp.TypeName = proto.String("." + string(fd.Message().FullName()))
	}

	if fd.Kind() == protoreflect.EnumKind {
		fdp.TypeName = proto.String("." + string(fd.Enum().FullName()))
	}

	if fd.IsList() {
		fdp.Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
	} else if fd.HasOptionalKeyword() {
		fdp.Label = descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
	}

	return fdp
}

// protoKindToType converts protoreflect.Kind to FieldDescriptorProto_Type
func protoKindToType(kind protoreflect.Kind) descriptorpb.FieldDescriptorProto_Type {
	switch kind {
	case protoreflect.BoolKind:
		return descriptorpb.FieldDescriptorProto_TYPE_BOOL
	case protoreflect.Int32Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_INT32
	case protoreflect.Sint32Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_SINT32
	case protoreflect.Uint32Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_UINT32
	case protoreflect.Int64Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_INT64
	case protoreflect.Sint64Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_SINT64
	case protoreflect.Uint64Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_UINT64
	case protoreflect.Sfixed32Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_SFIXED32
	case protoreflect.Fixed32Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_FIXED32
	case protoreflect.FloatKind:
		return descriptorpb.FieldDescriptorProto_TYPE_FLOAT
	case protoreflect.Sfixed64Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_SFIXED64
	case protoreflect.Fixed64Kind:
		return descriptorpb.FieldDescriptorProto_TYPE_FIXED64
	case protoreflect.DoubleKind:
		return descriptorpb.FieldDescriptorProto_TYPE_DOUBLE
	case protoreflect.StringKind:
		return descriptorpb.FieldDescriptorProto_TYPE_STRING
	case protoreflect.BytesKind:
		return descriptorpb.FieldDescriptorProto_TYPE_BYTES
	case protoreflect.MessageKind:
		return descriptorpb.FieldDescriptorProto_TYPE_MESSAGE
	case protoreflect.GroupKind:
		return descriptorpb.FieldDescriptorProto_TYPE_GROUP
	case protoreflect.EnumKind:
		return descriptorpb.FieldDescriptorProto_TYPE_ENUM
	default:
		return descriptorpb.FieldDescriptorProto_TYPE_STRING
	}
}

// buildNestedTypesMap builds a map of all message types in a file
func buildNestedTypesMap(fd protoreflect.FileDescriptor) map[string]*descriptorpb.DescriptorProto {
	result := make(map[string]*descriptorpb.DescriptorProto)
	for i := range fd.Messages().Len() {
		addMessageToMap(fd.Messages().Get(i), result)
	}
	return result
}

func addMessageToMap(md protoreflect.MessageDescriptor, result map[string]*descriptorpb.DescriptorProto) {
	result[string(md.Name())] = messageDescriptorToProto(md)
	result[string(md.FullName())] = messageDescriptorToProto(md)
	for i := range md.Messages().Len() {
		addMessageToMap(md.Messages().Get(i), result)
	}
}

// parseProtoContent parses a .proto file content string and returns the compiled file descriptor
func parseProtoContent(content string, filename string) (protoreflect.FileDescriptor, error) {
	// Create a resolver that provides the content from memory
	resolver := &protocompile.SourceResolver{
		Accessor: protocompile.SourceAccessorFromMap(map[string]string{
			filename: content,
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

	files, err := compiler.Compile(context.Background(), filename)
	if err != nil {
		return nil, fmt.Errorf("failed to compile proto: %w", err)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no files compiled")
	}

	return files[0], nil
}

// ProjectOptions contains options for projecting a proto message
type ProjectOptions struct {
	ProtoContent    string
	MessageName     string
	Fields          []string
	PackageName     string
	GenerateService bool
	ServiceName     string
}

// ProjectOutput contains the projected proto content and the mapping
type ProjectOutput struct {
	ProtoContent string
	Mapping      *pb.ProjectionMapping
}

// projectProtoContent takes proto content as a string and returns projected proto content with mapping
func projectProtoContent(opts ProjectOptions) (*ProjectOutput, error) {
	// Parse the proto content
	fd, err := parseProtoContent(opts.ProtoContent, "input.proto")
	if err != nil {
		return nil, fmt.Errorf("failed to parse proto content: %w", err)
	}

	// Find the target message
	var targetMsg protoreflect.MessageDescriptor
	for i := range fd.Messages().Len() {
		msg := fd.Messages().Get(i)
		if string(msg.Name()) == opts.MessageName {
			targetMsg = msg
			break
		}
	}

	if targetMsg == nil {
		var available []string
		for i := range fd.Messages().Len() {
			available = append(available, string(fd.Messages().Get(i).Name()))
		}
		return nil, fmt.Errorf("message '%s' not found. Available messages: %v", opts.MessageName, available)
	}

	// Build nested types map
	nestedTypes := buildNestedTypesMap(fd)

	// Convert target message to DescriptorProto and project
	targetDescProto := messageDescriptorToProto(targetMsg)
	projResult := ProjectDescriptor(targetDescProto, opts.Fields, nestedTypes)

	// Build the projection mapping
	mapping := &pb.ProjectionMapping{
		SourceMessageName:    opts.MessageName,
		ProjectedMessageName: projResult.Descriptor.GetName(),
	}
	for _, fm := range projResult.FieldMappings {
		mapping.FieldMappings = append(mapping.FieldMappings, &pb.FieldMapping{
			ProjectedFieldName:   fm.ProjectedFieldName,
			ProjectedFieldNumber: fm.ProjectedFieldNumber,
			SourcePath:           fm.SourcePath,
			SourceFieldNumbers:   fm.SourceFieldNumbers,
		})
	}

	// Determine output package
	outPackage := opts.PackageName
	if outPackage == "" {
		outPackage = string(fd.Package())
	}

	// Build the list of messages to include
	// We need to include the original message and its dependencies if generating a service
	var messages []*descriptorpb.DescriptorProto
	if opts.GenerateService {
		// Include original message and all its nested type dependencies
		messages = collectMessagesForService(fd, opts.MessageName)
		messages = append(messages, projResult.Descriptor)
	} else {
		messages = []*descriptorpb.DescriptorProto{projResult.Descriptor}
	}

	// Create output FileDescriptorProto
	outputFileDesc := &descriptorpb.FileDescriptorProto{
		Name:        proto.String("projected.proto"),
		Syntax:      proto.String(fd.Syntax().String()),
		MessageType: messages,
	}
	if outPackage != "" {
		outputFileDesc.Package = proto.String(outPackage)
	}

	// Add service definition if requested
	if opts.GenerateService {
		serviceName := opts.ServiceName
		if serviceName == "" {
			serviceName = opts.MessageName + "ConverterService"
		}

		// Build fully qualified type names
		inputTypeName := opts.MessageName
		outputTypeName := projResult.Descriptor.GetName()
		if outPackage != "" {
			inputTypeName = "." + outPackage + "." + opts.MessageName
			outputTypeName = "." + outPackage + "." + projResult.Descriptor.GetName()
		}

		outputFileDesc.Service = []*descriptorpb.ServiceDescriptorProto{
			{
				Name: proto.String(serviceName),
				Method: []*descriptorpb.MethodDescriptorProto{
					{
						Name:       proto.String("Convert"),
						InputType:  proto.String(inputTypeName),
						OutputType: proto.String(outputTypeName),
					},
				},
			},
		}
	}

	// Convert to rich descriptor
	outFd, err := protodesc.NewFile(outputFileDesc, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create output file descriptor: %w", err)
	}

	// Print to .proto format
	printer := &protoprint.Printer{}
	protoContentOut, err := printer.PrintProtoToString(outFd)
	if err != nil {
		return nil, fmt.Errorf("failed to print proto: %w", err)
	}

	return &ProjectOutput{
		ProtoContent: protoContentOut,
		Mapping:      mapping,
	}, nil
}

// collectMessagesForService collects the original message and all its nested type dependencies
func collectMessagesForService(fd protoreflect.FileDescriptor, messageName string) []*descriptorpb.DescriptorProto {
	var result []*descriptorpb.DescriptorProto
	collected := make(map[string]bool)

	var collect func(md protoreflect.MessageDescriptor)
	collect = func(md protoreflect.MessageDescriptor) {
		name := string(md.Name())
		if collected[name] {
			return
		}
		collected[name] = true
		result = append(result, messageDescriptorToProto(md))

		// Collect nested message types used by fields
		for i := range md.Fields().Len() {
			field := md.Fields().Get(i)
			if field.Kind() == protoreflect.MessageKind {
				collect(field.Message())
			}
		}
	}

	// Find and collect the target message
	for i := range fd.Messages().Len() {
		msg := fd.Messages().Get(i)
		if string(msg.Name()) == messageName {
			collect(msg)
			break
		}
	}

	return result
}

// protoProjectServer implements the gRPC ProtoProjectService
type protoProjectServer struct {
	pb.UnimplementedProtoProjectServiceServer
}

// Project implements the Project RPC method
func (s *protoProjectServer) Project(ctx context.Context, req *pb.ProjectRequest) (*pb.ProjectResponse, error) {
	// Validate request
	if req.ProtoContent == "" {
		return nil, status.Error(codes.InvalidArgument, "proto_content is required")
	}
	if req.MessageName == "" {
		return nil, status.Error(codes.InvalidArgument, "message_name is required")
	}
	if len(req.Fields) == 0 {
		return nil, status.Error(codes.InvalidArgument, "at least one field is required")
	}

	// Perform projection
	opts := ProjectOptions{
		ProtoContent:    req.ProtoContent,
		MessageName:     req.MessageName,
		Fields:          req.Fields,
		PackageName:     req.PackageName,
		GenerateService: req.GenerateService,
		ServiceName:     req.ServiceName,
	}

	output, err := projectProtoContent(opts)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "projection failed: %v", err)
	}

	return &pb.ProjectResponse{
		ProjectedProto: output.ProtoContent,
		Mapping:        output.Mapping,
	}, nil
}

// runServer starts the gRPC server
func runServer(port string) error {
	lis, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return fmt.Errorf("failed to listen: %w", err)
	}

	grpcServer := grpc.NewServer()
	pb.RegisterProtoProjectServiceServer(grpcServer, &protoProjectServer{})

	fmt.Printf("gRPC server listening on port %s\n", port)
	return grpcServer.Serve(lis)
}

func main() {
	// Command line flags
	inputFile := flag.String("input", "", "Input .proto file path")
	outputFile := flag.String("output", "", "Output .proto file path")
	messageName := flag.String("message", "", "Name of the message to project")
	fieldsStr := flag.String("fields", "", "Comma-separated list of fields to project (e.g., 'id,address.street,address.city')")
	packageName := flag.String("package", "", "Package name for output (defaults to input package)")
	serve := flag.Bool("serve", false, "Run as gRPC server")
	port := flag.String("port", "50051", "Port for gRPC server (default: 50051)")
	
	// New flags for server generation
	genService := flag.Bool("gen-service", false, "Generate a converter service definition in output proto")
	serviceName := flag.String("service-name", "", "Custom service name (defaults to <MessageName>ConverterService)")
	genServer := flag.String("gen-server", "", "Generate Go server code to this file (requires -gen-service)")
	serverPackage := flag.String("server-package", "main", "Go package name for generated server code")
	serveConverter := flag.Bool("serve-converter", false, "Run the generated converter service dynamically")
	buildServer := flag.Bool("build", false, "Automatically build the generated server (requires -gen-server)")
	runServerFlag := flag.Bool("run", false, "Build and run the generated server (requires -gen-server)")
	serverPort := flag.String("server-port", "50052", "Port for the generated server (with -run)")

	flag.Parse()

	// If -serve flag is set, run as gRPC server (ProtoProjectService)
	if *serve {
		if err := runServer(*port); err != nil {
			fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// If -serve-converter flag is set, run a dynamic converter server
	if *serveConverter {
		if *inputFile == "" {
			fmt.Fprintln(os.Stderr, "Error: -input is required with -serve-converter")
			os.Exit(1)
		}
		runDynamicConverterServer(*inputFile, *port)
		return
	}

	if *inputFile == "" || *outputFile == "" || *messageName == "" || *fieldsStr == "" {
		fmt.Fprintf(os.Stderr, "Usage: %s -input <input.proto> -output <output.proto> -message <MessageName> -fields <field1,field2,...>\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "\nOptions:\n")
		fmt.Fprintf(os.Stderr, "  -gen-service         Include a converter service in the output proto\n")
		fmt.Fprintf(os.Stderr, "  -service-name NAME   Custom name for the converter service\n")
		fmt.Fprintf(os.Stderr, "  -gen-server FILE     Generate Go server code to FILE (requires -gen-service)\n")
		fmt.Fprintf(os.Stderr, "  -server-package PKG  Go package name for generated server (default: main)\n")
		fmt.Fprintf(os.Stderr, "  -build               Automatically compile the generated server\n")
		fmt.Fprintf(os.Stderr, "  -run                 Build and run the generated server\n")
		fmt.Fprintf(os.Stderr, "  -server-port PORT    Port for the generated server (default: 50052)\n")
		fmt.Fprintf(os.Stderr, "\nServer modes:\n")
		fmt.Fprintf(os.Stderr, "  %s -serve [-port 50051]              Run ProtoProjectService\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -serve-converter -input FILE      Run converter service from proto file\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  %s -input person.proto -output projected.proto -message Person -fields 'id,address.street' -gen-service\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -input person.proto -output projected.proto -message Person -fields 'id,name' -gen-service -gen-server server.go\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -input person.proto -output out.proto -message Person -fields 'id,name' -gen-service -gen-server server.go -build\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -input person.proto -output out.proto -message Person -fields 'id,name' -gen-service -gen-server server.go -run\n", os.Args[0])
		os.Exit(1)
	}
	
	// Validate gen-server requires gen-service
	if *genServer != "" && !*genService {
		fmt.Fprintln(os.Stderr, "Error: -gen-server requires -gen-service")
		os.Exit(1)
	}
	
	// Validate -build and -run require -gen-server
	if (*buildServer || *runServerFlag) && *genServer == "" {
		fmt.Fprintln(os.Stderr, "Error: -build and -run require -gen-server")
		os.Exit(1)
	}

	_ = serviceName // used below
	_ = serverPort  // used below

	// Parse the input .proto file
	fd, err := parseProtoFile(*inputFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse input file: %v\n", err)
		os.Exit(1)
	}

	// Find the target message
	var targetMsg protoreflect.MessageDescriptor
	for i := range fd.Messages().Len() {
		msg := fd.Messages().Get(i)
		if string(msg.Name()) == *messageName {
			targetMsg = msg
			break
		}
	}

	if targetMsg == nil {
		fmt.Fprintf(os.Stderr, "Message '%s' not found in %s\n", *messageName, *inputFile)
		fmt.Fprintf(os.Stderr, "Available messages:\n")
		for i := range fd.Messages().Len() {
			fmt.Fprintf(os.Stderr, "  - %s\n", fd.Messages().Get(i).Name())
		}
		os.Exit(1)
	}

	// Parse projection fields
	projection := strings.Split(*fieldsStr, ",")
	for i := range projection {
		projection[i] = strings.TrimSpace(projection[i])
	}

	// Build nested types map
	nestedTypes := buildNestedTypesMap(fd)

	// Convert target message to DescriptorProto and project
	targetDescProto := messageDescriptorToProto(targetMsg)
	projResult := ProjectDescriptor(targetDescProto, projection, nestedTypes)

	// Determine output package
	outPackage := *packageName
	if outPackage == "" {
		outPackage = string(fd.Package())
	}

	// Build the list of messages to include
	var messages []*descriptorpb.DescriptorProto
	if *genService {
		// Include original message and all its nested type dependencies
		messages = collectMessagesForService(fd, *messageName)
		messages = append(messages, projResult.Descriptor)
	} else {
		messages = []*descriptorpb.DescriptorProto{projResult.Descriptor}
	}

	// Create output FileDescriptorProto
	outputFileDesc := &descriptorpb.FileDescriptorProto{
		Name:        proto.String(filepath.Base(*outputFile)),
		Syntax:      proto.String(fd.Syntax().String()),
		MessageType: messages,
	}
	if outPackage != "" {
		outputFileDesc.Package = proto.String(outPackage)
	}

	// Add service definition if requested
	if *genService {
		svcName := *serviceName
		if svcName == "" {
			svcName = *messageName + "ConverterService"
		}

		// Build fully qualified type names
		inputTypeName := *messageName
		outputTypeName := projResult.Descriptor.GetName()
		if outPackage != "" {
			inputTypeName = "." + outPackage + "." + *messageName
			outputTypeName = "." + outPackage + "." + projResult.Descriptor.GetName()
		}

		outputFileDesc.Service = []*descriptorpb.ServiceDescriptorProto{
			{
				Name: proto.String(svcName),
				Method: []*descriptorpb.MethodDescriptorProto{
					{
						Name:       proto.String("Convert"),
						InputType:  proto.String(inputTypeName),
						OutputType: proto.String(outputTypeName),
					},
				},
			},
		}
	}

	// Convert to rich descriptor
	outFd, err := protodesc.NewFile(outputFileDesc, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create output file descriptor: %v\n", err)
		os.Exit(1)
	}

	// Print to .proto format
	printer := &protoprint.Printer{}
	protoContent, err := printer.PrintProtoToString(outFd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to print proto: %v\n", err)
		os.Exit(1)
	}

	// Write to output file
	if err := os.WriteFile(*outputFile, []byte(protoContent), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to write output file: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Projected %s from %s\n", *messageName, *inputFile)
	fmt.Printf("Fields: %v\n", projection)
	fmt.Printf("Written to: %s\n", *outputFile)
	fmt.Println("\n--- Generated content ---")
	fmt.Print(protoContent)

	// Print field mappings
	fmt.Println("\n--- Field Mappings ---")
	fmt.Printf("Source: %s -> Projected: %s\n", *messageName, projResult.Descriptor.GetName())
	for _, fm := range projResult.FieldMappings {
		fmt.Printf("  %s (field %d) <- %v (fields %v)\n",
			fm.ProjectedFieldName, fm.ProjectedFieldNumber,
			fm.SourcePath, fm.SourceFieldNumbers)
	}

	// Generate Go server code if requested
	if *genServer != "" {
		// Build the projection mapping
		mapping := &pb.ProjectionMapping{
			SourceMessageName:    *messageName,
			ProjectedMessageName: projResult.Descriptor.GetName(),
		}
		for _, fm := range projResult.FieldMappings {
			mapping.FieldMappings = append(mapping.FieldMappings, &pb.FieldMapping{
				ProjectedFieldName:   fm.ProjectedFieldName,
				ProjectedFieldNumber: fm.ProjectedFieldNumber,
				SourcePath:           fm.SourcePath,
				SourceFieldNumbers:   fm.SourceFieldNumbers,
			})
		}

		// Generate server code using the generator package
		serverCode, err := generateServerCode(protoContent, mapping, *serverPackage, *outputFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to generate server code: %v\n", err)
			os.Exit(1)
		}

		if err := os.WriteFile(*genServer, []byte(serverCode), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to write server code: %v\n", err)
			os.Exit(1)
		}

		fmt.Printf("\nGenerated server code written to: %s\n", *genServer)

		// Build the generated server if requested
		if *buildServer || *runServerFlag {
			binaryPath, err := buildGeneratedServer(*genServer)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Failed to build server: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("Built server binary: %s\n", binaryPath)

			// Run the server if requested
			if *runServerFlag {
				fmt.Printf("\nStarting server on port %s...\n", *serverPort)
				if err := runGeneratedServer(binaryPath, *serverPort); err != nil {
					fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
					os.Exit(1)
				}
			}
		}
	}
}

// buildGeneratedServer compiles the generated server Go file into a binary
// Uses `go build` via os/exec, automatically finding the module root
func buildGeneratedServer(serverGoFile string) (string, error) {
	// Get absolute path for the Go file
	absGoFile, err := filepath.Abs(serverGoFile)
	if err != nil {
		return "", fmt.Errorf("failed to get absolute path: %w", err)
	}

	// Find the module root (directory containing go.mod)
	moduleRoot, err := findModuleRoot(filepath.Dir(absGoFile))
	if err != nil {
		return "", fmt.Errorf("failed to find module root: %w", err)
	}

	// Calculate output binary path (same directory as .go file, without .go extension)
	binaryPath := strings.TrimSuffix(absGoFile, ".go")
	
	// Build command: go build -o <binary> <source.go>
	// Run from module root so go.mod is found
	cmd := exec.Command("go", "build", "-o", binaryPath, absGoFile)
	cmd.Dir = moduleRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	fmt.Printf("Building server: go build -o %s %s\n", binaryPath, absGoFile)
	fmt.Printf("  (from module root: %s)\n", moduleRoot)

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("go build failed: %w", err)
	}

	return binaryPath, nil
}

// findModuleRoot walks up the directory tree to find go.mod
func findModuleRoot(startDir string) (string, error) {
	dir := startDir
	for {
		goModPath := filepath.Join(dir, "go.mod")
		if _, err := os.Stat(goModPath); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			// Reached filesystem root
			return "", fmt.Errorf("go.mod not found in any parent directory of %s", startDir)
		}
		dir = parent
	}
}

// runGeneratedServer executes the compiled server binary
func runGeneratedServer(binaryPath string, port string) error {
	// Set the port via environment variable (the generated server reads PORT env var)
	cmd := exec.Command(binaryPath)
	cmd.Env = append(os.Environ(), "PORT="+port)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Handle Ctrl+C gracefully
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}

	fmt.Printf("Server PID: %d\n", cmd.Process.Pid)
	fmt.Println("Press Ctrl+C to stop the server")

	// Wait for either the process to exit or a signal
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case <-sigChan:
		fmt.Println("\nShutting down server...")
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			cmd.Process.Kill()
		}
		return nil
	case err := <-done:
		return err
	}
}

// runDynamicConverterServer runs a converter service from a proto file with service definition
func runDynamicConverterServer(protoFile string, port string) {
	content, err := os.ReadFile(protoFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to read proto file: %v\n", err)
		os.Exit(1)
	}

	// Try to infer the mapping from the proto - this is a simplified version
	// In production, you'd want to load this from a stored mapping file
	fmt.Printf("Loading converter service from %s...\n", protoFile)
	fmt.Printf("Note: Field mappings need to be provided separately for full functionality.\n")
	fmt.Printf("Use -gen-server to generate a proper server implementation.\n")
	fmt.Printf("\nProto content:\n%s\n", string(content))
}

// generateServerCode generates Go server implementation code
func generateServerCode(protoContent string, mapping *pb.ProjectionMapping, packageName string, protoFileName string) (string, error) {
	// Template uses <<>> delimiters to avoid conflict with Go's {} braces
	tmpl := `// Code generated by statue2. DO NOT EDIT.
package <<.PackageName>>

import (
	"context"
	"fmt"
	"net"
	"os"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/reporter"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// ProtoSchema contains the service definition
const ProtoSchema = <<.ProtoContentQuoted>>

// converterServiceServer is the service interface for gRPC registration
type converterServiceServer interface{}

// ConverterServer implements the converter gRPC service
type ConverterServer struct {
	inputMsgDesc  protoreflect.MessageDescriptor
	outputMsgDesc protoreflect.MessageDescriptor
}

// FieldMapping describes a field mapping
type FieldMapping struct {
	ProjectedFieldNumber int32
	SourceFieldNumbers   []int32
}

// Field mappings from source to projected message
var fieldMappings = []FieldMapping{
<<range .Mappings>>	{ProjectedFieldNumber: <<.ProjectedFieldNumber>>, SourceFieldNumbers: []int32{<<range $i, $n := .SourceFieldNumbers>><<if $i>>, <<end>><<$n>><<end>>}},
<<end>>}

// NewConverterServer creates a new converter server
func NewConverterServer() (*ConverterServer, error) {
	inputDesc, outputDesc, err := parseSchema(ProtoSchema, "<<.InputMessage>>", "<<.OutputMessage>>")
	if err != nil {
		return nil, err
	}
	return &ConverterServer{
		inputMsgDesc:  inputDesc,
		outputMsgDesc: outputDesc,
	}, nil
}

// Convert converts the input message to the projected output
func (s *ConverterServer) Convert(ctx context.Context, req proto.Message) (proto.Message, error) {
	outputMsg := dynamicpb.NewMessage(s.outputMsgDesc)
	srcReflect := req.ProtoReflect()

	for _, fm := range fieldMappings {
		value, err := extractValue(srcReflect, fm.SourceFieldNumbers)
		if err != nil {
			continue
		}
		fd := s.outputMsgDesc.Fields().ByNumber(protoreflect.FieldNumber(fm.ProjectedFieldNumber))
		if fd != nil && value.IsValid() {
			outputMsg.Set(fd, value)
		}
	}
	return outputMsg, nil
}

func extractValue(msg protoreflect.Message, fieldNumbers []int32) (protoreflect.Value, error) {
	current := msg
	for i, fieldNum := range fieldNumbers {
		fd := current.Descriptor().Fields().ByNumber(protoreflect.FieldNumber(fieldNum))
		if fd == nil {
			return protoreflect.Value{}, fmt.Errorf("field %d not found", fieldNum)
		}
		if i < len(fieldNumbers)-1 {
			if fd.Kind() != protoreflect.MessageKind {
				return protoreflect.Value{}, fmt.Errorf("field %d is not a message", fieldNum)
			}
			current = current.Get(fd).Message()
		} else {
			return current.Get(fd), nil
		}
	}
	return protoreflect.Value{}, fmt.Errorf("empty path")
}

func parseSchema(content, inputName, outputName string) (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor, error) {
	resolver := &protocompile.SourceResolver{
		Accessor: protocompile.SourceAccessorFromMap(map[string]string{"service.proto": content}),
	}
	compiler := protocompile.Compiler{
		Resolver: resolver,
		Reporter: reporter.NewReporter(func(err reporter.ErrorWithPos) error { return err }, nil),
	}
	files, err := compiler.Compile(context.Background(), "service.proto")
	if err != nil {
		return nil, nil, err
	}
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("no files compiled")
	}
	fd := files[0]
	inputDesc := fd.Messages().ByName(protoreflect.Name(inputName))
	outputDesc := fd.Messages().ByName(protoreflect.Name(outputName))
	if inputDesc == nil || outputDesc == nil {
		return nil, nil, fmt.Errorf("messages not found")
	}
	return inputDesc, outputDesc, nil
}

func (s *ConverterServer) handleConvert(srv interface{}, ctx context.Context, dec func(interface{}) error, interceptor grpc.UnaryServerInterceptor) (interface{}, error) {
	inputMsg := dynamicpb.NewMessage(s.inputMsgDesc)
	if err := dec(inputMsg); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "failed to decode: %v", err)
	}
	if interceptor == nil {
		return s.Convert(ctx, inputMsg)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/<<.FullServiceName>>/Convert"}
	return interceptor(ctx, inputMsg, info, func(ctx context.Context, req interface{}) (interface{}, error) {
		return s.Convert(ctx, req.(proto.Message))
	})
}

// RunServer starts the gRPC server
func (s *ConverterServer) RunServer(port string) error {
	lis, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return fmt.Errorf("failed to listen: %w", err)
	}
	grpcServer := grpc.NewServer()
	serviceDesc := &grpc.ServiceDesc{
		ServiceName: "<<.FullServiceName>>",
		HandlerType: (*converterServiceServer)(nil),
		Methods:     []grpc.MethodDesc{{MethodName: "Convert", Handler: s.handleConvert}},
		Streams:     []grpc.StreamDesc{},
		Metadata:    "<<.ProtoFileName>>",
	}
	grpcServer.RegisterService(serviceDesc, s)
	reflection.Register(grpcServer)
	fmt.Printf("Converter server listening on port %s\n", port)
	return grpcServer.Serve(lis)
}

// Main function to run the server standalone
func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "50052"
	}
	
	server, err := NewConverterServer()
	if err != nil {
		fmt.Printf("Failed to create server: %v\n", err)
		return
	}
	if err := server.RunServer(port); err != nil {
		fmt.Printf("Server error: %v\n", err)
	}
}
`

	// Extract service info from proto content
	serviceInfo, err := extractServiceInfoFromProto(protoContent)
	if err != nil {
		return "", fmt.Errorf("failed to extract service info: %w", err)
	}

	// Quote the proto content for embedding as a raw string literal
	quotedProto := "`" + strings.ReplaceAll(protoContent, "`", "` + \"`\" + `") + "`"

	// Prepare template data
	data := struct {
		PackageName        string
		ProtoContentQuoted string
		ProtoFileName      string
		InputMessage       string
		OutputMessage      string
		FullServiceName    string
		Mappings           []*pb.FieldMapping
	}{
		PackageName:        packageName,
		ProtoContentQuoted: quotedProto,
		ProtoFileName:      protoFileName,
		InputMessage:       mapping.SourceMessageName,
		OutputMessage:      mapping.ProjectedMessageName,
		FullServiceName:    serviceInfo.FullServiceName,
		Mappings:           mapping.FieldMappings,
	}

	// Use text/template with custom delimiters to avoid conflict with Go braces
	t, err := template.New("server").Delims("<<", ">>").Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var buf strings.Builder
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}

// ServiceInfo holds extracted service information
type ServiceInfo struct {
	ServiceName     string
	FullServiceName string
}

// extractServiceInfoFromProto extracts service information from proto content
func extractServiceInfoFromProto(protoContent string) (*ServiceInfo, error) {
	resolver := &protocompile.SourceResolver{
		Accessor: protocompile.SourceAccessorFromMap(map[string]string{
			"service.proto": protoContent,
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

	files, err := compiler.Compile(context.Background(), "service.proto")
	if err != nil {
		return nil, fmt.Errorf("failed to compile proto: %w", err)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no files compiled")
	}

	fd := files[0]

	if fd.Services().Len() == 0 {
		return nil, fmt.Errorf("no service found in proto")
	}

	svc := fd.Services().Get(0)
	return &ServiceInfo{
		ServiceName:     string(svc.Name()),
		FullServiceName: string(svc.FullName()),
	}, nil
}
