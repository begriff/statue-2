package generator

import (
	"context"
	"fmt"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"statue2/pb"
)

// dynamicConverterServiceServer is the service interface for gRPC registration
type dynamicConverterServiceServer interface{}

// DynamicConverterServer is a gRPC server that handles conversion at runtime
// without requiring generated code
type DynamicConverterServer struct {
	protoSchema   string
	inputMsgDesc  protoreflect.MessageDescriptor
	outputMsgDesc protoreflect.MessageDescriptor
	fieldMappings []*pb.FieldMapping
	serviceInfo   *ServiceInfo
	grpcServer    *grpc.Server
}

// NewDynamicConverterServer creates a new dynamic converter server
func NewDynamicConverterServer(protoContent string, mapping *pb.ProjectionMapping) (*DynamicConverterServer, error) {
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

	return &DynamicConverterServer{
		protoSchema:   protoContent,
		inputMsgDesc:  inputDesc,
		outputMsgDesc: outputDesc,
		fieldMappings: mapping.FieldMappings,
		serviceInfo:   serviceInfo,
	}, nil
}

// Convert performs the actual conversion from input to output message
func (s *DynamicConverterServer) Convert(ctx context.Context, req proto.Message) (proto.Message, error) {
	// Create output message
	outputMsg := dynamicpb.NewMessage(s.outputMsgDesc)

	// Apply field mappings
	srcReflect := req.ProtoReflect()
	for _, fm := range s.fieldMappings {
		value, err := s.extractProtoValue(srcReflect, fm.SourceFieldNumbers)
		if err != nil {
			// Log but continue - some fields might be optional
			continue
		}

		fd := s.outputMsgDesc.Fields().ByNumber(protoreflect.FieldNumber(fm.ProjectedFieldNumber))
		if fd == nil {
			return nil, status.Errorf(codes.Internal, "field number %d not found in output schema", fm.ProjectedFieldNumber)
		}

		if value.IsValid() {
			outputMsg.Set(fd, value)
		}
	}

	return outputMsg, nil
}

// extractProtoValue navigates the field path and returns the protoreflect.Value
func (s *DynamicConverterServer) extractProtoValue(msg protoreflect.Message, fieldNumbers []int32) (protoreflect.Value, error) {
	current := msg

	for i, fieldNum := range fieldNumbers {
		fd := current.Descriptor().Fields().ByNumber(protoreflect.FieldNumber(fieldNum))
		if fd == nil {
			return protoreflect.Value{}, fmt.Errorf("field number %d not found", fieldNum)
		}

		if i < len(fieldNumbers)-1 {
			// Intermediate field - must be a message, descend into it
			if fd.Kind() != protoreflect.MessageKind {
				return protoreflect.Value{}, fmt.Errorf("field %d is not a message but path continues", fieldNum)
			}
			fieldValue := current.Get(fd)
			if !fieldValue.Message().IsValid() {
				// Field is not set, return invalid value
				return protoreflect.Value{}, nil
			}
			current = fieldValue.Message()
		} else {
			// Terminal field - return the value
			return current.Get(fd), nil
		}
	}

	return protoreflect.Value{}, fmt.Errorf("empty field path")
}

// handleConvert is the gRPC handler wrapper for the Convert method
func (s *DynamicConverterServer) handleConvert(srv interface{}, ctx context.Context, dec func(interface{}) error, interceptor grpc.UnaryServerInterceptor) (interface{}, error) {
	// Create a dynamic message for the input
	inputMsg := dynamicpb.NewMessage(s.inputMsgDesc)
	if err := dec(inputMsg); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "failed to decode input: %v", err)
	}

	if interceptor == nil {
		return s.Convert(ctx, inputMsg)
	}

	info := &grpc.UnaryServerInfo{
		Server:     srv,
		FullMethod: "/" + s.serviceInfo.FullServiceName + "/Convert",
	}
	handler := func(ctx context.Context, req interface{}) (interface{}, error) {
		return s.Convert(ctx, req.(proto.Message))
	}
	return interceptor(ctx, inputMsg, info, handler)
}

// Start starts the gRPC server on the specified port
func (s *DynamicConverterServer) Start(port string) error {
	lis, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return fmt.Errorf("failed to listen: %w", err)
	}

	s.grpcServer = grpc.NewServer()

	// Register the dynamic service
	serviceDesc := &grpc.ServiceDesc{
		ServiceName: s.serviceInfo.FullServiceName,
		HandlerType: (*dynamicConverterServiceServer)(nil),
		Methods: []grpc.MethodDesc{
			{
				MethodName: "Convert",
				Handler:    s.handleConvert,
			},
		},
		Streams:  []grpc.StreamDesc{},
		Metadata: "dynamic_service.proto",
	}
	s.grpcServer.RegisterService(serviceDesc, s)

	// Enable reflection for debugging and discovery
	reflection.Register(s.grpcServer)

	fmt.Printf("%s gRPC server listening on port %s\n", s.serviceInfo.ServiceName, port)
	fmt.Printf("  Service: %s\n", s.serviceInfo.FullServiceName)
	fmt.Printf("  Input:   %s\n", s.inputMsgDesc.FullName())
	fmt.Printf("  Output:  %s\n", s.outputMsgDesc.FullName())

	return s.grpcServer.Serve(lis)
}

// Stop gracefully stops the gRPC server
func (s *DynamicConverterServer) Stop() {
	if s.grpcServer != nil {
		s.grpcServer.GracefulStop()
	}
}

// ServiceName returns the service name
func (s *DynamicConverterServer) ServiceName() string {
	return s.serviceInfo.ServiceName
}

// FullServiceName returns the fully qualified service name
func (s *DynamicConverterServer) FullServiceName() string {
	return s.serviceInfo.FullServiceName
}

// GetInputMessageDescriptor returns the input message descriptor
func (s *DynamicConverterServer) GetInputMessageDescriptor() protoreflect.MessageDescriptor {
	return s.inputMsgDesc
}

// GetOutputMessageDescriptor returns the output message descriptor
func (s *DynamicConverterServer) GetOutputMessageDescriptor() protoreflect.MessageDescriptor {
	return s.outputMsgDesc
}

// GetProtoSchema returns the proto schema
func (s *DynamicConverterServer) GetProtoSchema() string {
	return s.protoSchema
}

// CreateInputMessage creates a new input message instance
func (s *DynamicConverterServer) CreateInputMessage() *dynamicpb.Message {
	return dynamicpb.NewMessage(s.inputMsgDesc)
}

// CreateOutputMessage creates a new output message instance
func (s *DynamicConverterServer) CreateOutputMessage() *dynamicpb.Message {
	return dynamicpb.NewMessage(s.outputMsgDesc)
}

// MultiServiceServer manages multiple dynamic converter servers
type MultiServiceServer struct {
	servers    []*DynamicConverterServer
	grpcServer *grpc.Server
}

// NewMultiServiceServer creates a new multi-service server
func NewMultiServiceServer() *MultiServiceServer {
	return &MultiServiceServer{
		servers: make([]*DynamicConverterServer, 0),
	}
}

// AddService adds a new converter service to the server
func (m *MultiServiceServer) AddService(protoContent string, mapping *pb.ProjectionMapping) error {
	srv, err := NewDynamicConverterServer(protoContent, mapping)
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}
	m.servers = append(m.servers, srv)
	return nil
}

// Start starts the multi-service gRPC server on the specified port
func (m *MultiServiceServer) Start(port string) error {
	lis, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return fmt.Errorf("failed to listen: %w", err)
	}

	m.grpcServer = grpc.NewServer()

	// Register all services
	for _, srv := range m.servers {
		serviceDesc := &grpc.ServiceDesc{
			ServiceName: srv.serviceInfo.FullServiceName,
			HandlerType: (*dynamicConverterServiceServer)(nil),
			Methods: []grpc.MethodDesc{
				{
					MethodName: "Convert",
					Handler:    srv.handleConvert,
				},
			},
			Streams:  []grpc.StreamDesc{},
			Metadata: "dynamic_service.proto",
		}
		m.grpcServer.RegisterService(serviceDesc, srv)
		fmt.Printf("Registered service: %s\n", srv.serviceInfo.FullServiceName)
	}

	// Enable reflection
	reflection.Register(m.grpcServer)

	fmt.Printf("\nMulti-service gRPC server listening on port %s\n", port)
	return m.grpcServer.Serve(lis)
}

// Stop gracefully stops the multi-service server
func (m *MultiServiceServer) Stop() {
	if m.grpcServer != nil {
		m.grpcServer.GracefulStop()
	}
}

// GetServices returns all registered services
func (m *MultiServiceServer) GetServices() []*DynamicConverterServer {
	return m.servers
}
