package generator

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"text/template"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/reporter"
	"google.golang.org/protobuf/reflect/protoreflect"

	"statue2/pb"
)

// ServerTemplateData contains the data for generating a server implementation
type ServerTemplateData struct {
	PackageName       string
	ServerStructName  string
	ServiceName       string
	FullServiceName   string
	InputMessageName  string
	OutputMessageName string
	ProtoFileName     string
	FieldMappings     []FieldMappingData
}

// FieldMappingData contains field mapping information for the template
type FieldMappingData struct {
	ProjectedFieldName   string
	ProjectedFieldNumber int32
	SourcePath           []string
	SourceFieldNumbers   []int32
}

// GeneratorOptions contains options for generating server code
type GeneratorOptions struct {
	// ProtoContent is the generated service proto content
	ProtoContent string
	// Mapping is the projection mapping from the Project operation
	Mapping *pb.ProjectionMapping
	// PackageName is the Go package name for the generated code
	PackageName string
	// ProtoFileName is the original proto file name (for metadata)
	ProtoFileName string
}

// GenerateServerCode generates Go server code from a projected proto and mapping
func GenerateServerCode(opts GeneratorOptions) (string, error) {
	// Parse the proto to extract service information
	serviceInfo, err := extractServiceInfo(opts.ProtoContent)
	if err != nil {
		return "", fmt.Errorf("failed to extract service info: %w", err)
	}

	// Build template data
	data := ServerTemplateData{
		PackageName:       opts.PackageName,
		ServerStructName:  serviceInfo.ServiceName + "Server",
		ServiceName:       serviceInfo.ServiceName,
		FullServiceName:   serviceInfo.FullServiceName,
		InputMessageName:  opts.Mapping.SourceMessageName,
		OutputMessageName: opts.Mapping.ProjectedMessageName,
		ProtoFileName:     opts.ProtoFileName,
	}

	// Convert field mappings
	for _, fm := range opts.Mapping.FieldMappings {
		data.FieldMappings = append(data.FieldMappings, FieldMappingData{
			ProjectedFieldName:   fm.ProjectedFieldName,
			ProjectedFieldNumber: fm.ProjectedFieldNumber,
			SourcePath:           fm.SourcePath,
			SourceFieldNumbers:   fm.SourceFieldNumbers,
		})
	}

	// Parse and execute template with custom delimiters
	tmpl, err := template.New("server").Delims("<<", ">>").Parse(ServerTemplate)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}

// ServiceInfo contains extracted service information from a proto
type ServiceInfo struct {
	ServiceName     string
	FullServiceName string
	PackageName     string
	InputMessage    string
	OutputMessage   string
}

// extractServiceInfo parses a proto content and extracts the service definition
func extractServiceInfo(protoContent string) (*ServiceInfo, error) {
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

	// Find the first service
	if fd.Services().Len() == 0 {
		return nil, fmt.Errorf("no service found in proto")
	}

	svc := fd.Services().Get(0)
	
	info := &ServiceInfo{
		ServiceName:     string(svc.Name()),
		FullServiceName: string(svc.FullName()),
		PackageName:     string(fd.Package()),
	}

	// Get the Convert method input/output
	if svc.Methods().Len() > 0 {
		method := svc.Methods().Get(0) // Assume "Convert" is the first method
		info.InputMessage = string(method.Input().Name())
		info.OutputMessage = string(method.Output().Name())
	}

	return info, nil
}

// GenerateRuntimeServer generates a server that can be instantiated at runtime
// without code generation - useful for dynamic scenarios
type RuntimeServer struct {
	protoSchema   string
	inputMsgDesc  protoreflect.MessageDescriptor
	outputMsgDesc protoreflect.MessageDescriptor
	fieldMappings []*pb.FieldMapping
	serviceInfo   *ServiceInfo
}

// NewRuntimeServer creates a new runtime server from proto content and mapping
func NewRuntimeServer(protoContent string, mapping *pb.ProjectionMapping) (*RuntimeServer, error) {
	// Extract service info
	serviceInfo, err := extractServiceInfo(protoContent)
	if err != nil {
		return nil, fmt.Errorf("failed to extract service info: %w", err)
	}

	// Parse message descriptors
	inputDesc, outputDesc, err := parseMessageDescriptors(protoContent, 
		mapping.SourceMessageName, mapping.ProjectedMessageName)
	if err != nil {
		return nil, fmt.Errorf("failed to parse message descriptors: %w", err)
	}

	return &RuntimeServer{
		protoSchema:   protoContent,
		inputMsgDesc:  inputDesc,
		outputMsgDesc: outputDesc,
		fieldMappings: mapping.FieldMappings,
		serviceInfo:   serviceInfo,
	}, nil
}

// parseMessageDescriptors parses proto content and returns the message descriptors
func parseMessageDescriptors(protoContent, inputMsgName, outputMsgName string) (protoreflect.MessageDescriptor, protoreflect.MessageDescriptor, error) {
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
		return nil, nil, fmt.Errorf("failed to compile proto: %w", err)
	}

	if len(files) == 0 {
		return nil, nil, fmt.Errorf("no files compiled")
	}

	fd := files[0]

	inputDesc := fd.Messages().ByName(protoreflect.Name(inputMsgName))
	if inputDesc == nil {
		return nil, nil, fmt.Errorf("input message %s not found", inputMsgName)
	}

	outputDesc := fd.Messages().ByName(protoreflect.Name(outputMsgName))
	if outputDesc == nil {
		return nil, nil, fmt.Errorf("output message %s not found", outputMsgName)
	}

	return inputDesc, outputDesc, nil
}

// ServiceName returns the service name
func (s *RuntimeServer) ServiceName() string {
	return s.serviceInfo.ServiceName
}

// FullServiceName returns the fully qualified service name
func (s *RuntimeServer) FullServiceName() string {
	return s.serviceInfo.FullServiceName
}

// InputMessageDescriptor returns the input message descriptor
func (s *RuntimeServer) InputMessageDescriptor() protoreflect.MessageDescriptor {
	return s.inputMsgDesc
}

// OutputMessageDescriptor returns the output message descriptor
func (s *RuntimeServer) OutputMessageDescriptor() protoreflect.MessageDescriptor {
	return s.outputMsgDesc
}

// ProtoSchema returns the proto schema
func (s *RuntimeServer) ProtoSchema() string {
	return s.protoSchema
}

// GetFieldMappings returns the field mappings
func (s *RuntimeServer) GetFieldMappings() []*pb.FieldMapping {
	return s.fieldMappings
}

// EmbeddedServerTemplate is a simpler template for embedding the server logic
// directly without external dependencies. Uses <<>> delimiters.
const EmbeddedServerTemplate = `// Code generated by statue2 generator. DO NOT EDIT.
// Server implementation for <<.ServiceName>>
package <<.PackageName>>

import (
	"context"
	"fmt"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Embedded proto schema for <<.ServiceName>>
const <<.ServerStructName>>ProtoSchema = <<.ProtoSchemaQuoted>>

// <<.ServerStructName>> implements the <<.ServiceName>> converter service
type <<.ServerStructName>> struct {
	inputMsgDesc  protoreflect.MessageDescriptor
	outputMsgDesc protoreflect.MessageDescriptor
}

// fieldMapping describes a field mapping from source to projected message
type fieldMapping struct {
	projectedFieldNumber int32
	sourceFieldNumbers   []int32
}

// field mappings for <<.ServiceName>>
var <<.ServerStructName | toLower>>FieldMappings = []fieldMapping{
<<- range .FieldMappings>>
	{projectedFieldNumber: <<.ProjectedFieldNumber>>, sourceFieldNumbers: []int32{<<- range $i, $n := .SourceFieldNumbers>><<if $i>>, <<end>><<$n>><<end ->>}},
<<- end>>
}

// Convert converts the input message to the projected output message
func (s *<<.ServerStructName>>) Convert(ctx context.Context, input proto.Message) (proto.Message, error) {
	outputMsg := dynamicpb.NewMessage(s.outputMsgDesc)
	srcReflect := input.ProtoReflect()

	for _, fm := range <<.ServerStructName | toLower>>FieldMappings {
		value, err := extractFieldValue(srcReflect, fm.sourceFieldNumbers)
		if err != nil {
			continue // Skip fields that can't be extracted
		}
		
		fd := s.outputMsgDesc.Fields().ByNumber(protoreflect.FieldNumber(fm.projectedFieldNumber))
		if fd != nil && value.IsValid() {
			outputMsg.Set(fd, value)
		}
	}

	return outputMsg, nil
}

// extractFieldValue navigates nested fields and returns the value
func extractFieldValue(msg protoreflect.Message, fieldNumbers []int32) (protoreflect.Value, error) {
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
`

// GenerateEmbeddedServerCode generates a self-contained server with embedded schema
func GenerateEmbeddedServerCode(opts GeneratorOptions) (string, error) {
	serviceInfo, err := extractServiceInfo(opts.ProtoContent)
	if err != nil {
		return "", fmt.Errorf("failed to extract service info: %w", err)
	}

	// Quote the proto schema for embedding as a raw string literal
	quotedSchema := "`" + strings.ReplaceAll(opts.ProtoContent, "`", "` + \"`\" + `") + "`"

	data := struct {
		ServerTemplateData
		ProtoSchemaQuoted string
	}{
		ServerTemplateData: ServerTemplateData{
			PackageName:       opts.PackageName,
			ServerStructName:  serviceInfo.ServiceName + "Server",
			ServiceName:       serviceInfo.ServiceName,
			FullServiceName:   serviceInfo.FullServiceName,
			InputMessageName:  opts.Mapping.SourceMessageName,
			OutputMessageName: opts.Mapping.ProjectedMessageName,
			ProtoFileName:     opts.ProtoFileName,
		},
		ProtoSchemaQuoted: quotedSchema,
	}

	for _, fm := range opts.Mapping.FieldMappings {
		data.FieldMappings = append(data.FieldMappings, FieldMappingData{
			ProjectedFieldName:   fm.ProjectedFieldName,
			ProjectedFieldNumber: fm.ProjectedFieldNumber,
			SourcePath:           fm.SourcePath,
			SourceFieldNumbers:   fm.SourceFieldNumbers,
		})
	}

	funcMap := template.FuncMap{
		"toLower": strings.ToLower,
	}

	tmpl, err := template.New("embedded").Delims("<<", ">>").Funcs(funcMap).Parse(EmbeddedServerTemplate)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}
