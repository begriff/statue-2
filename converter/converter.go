package converter

import (
	"context"
	"fmt"
	"strings"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/parser"
	"github.com/bufbuild/protocompile/reporter"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"statue2/pb"
)

// Converter uses a ProjectionMapping to convert source messages to projected messages
type Converter struct {
	mapping *pb.ProjectionMapping
}

// New creates a new Converter from a ProjectionMapping
func New(mapping *pb.ProjectionMapping) *Converter {
	return &Converter{mapping: mapping}
}

// Convert takes a source proto message and returns a map of projected field values.
// The map keys are the projected field names, values are the extracted values.
// This can be used to populate a projected message or for other purposes.
func (c *Converter) Convert(source proto.Message) (map[string]any, error) {
	srcReflect := source.ProtoReflect()
	result := make(map[string]any)

	for _, fm := range c.mapping.FieldMappings {
		value, err := c.extractValue(srcReflect, fm.SourceFieldNumbers)
		if err != nil {
			return nil, fmt.Errorf("failed to extract %s: %w", fm.ProjectedFieldName, err)
		}
		result[fm.ProjectedFieldName] = value
	}

	return result, nil
}

// ConvertToProtoValues returns a map of field number -> protoreflect.Value
// This is useful for populating a dynamically created proto message
func (c *Converter) ConvertToProtoValues(source proto.Message) (map[int32]protoreflect.Value, error) {
	srcReflect := source.ProtoReflect()
	result := make(map[int32]protoreflect.Value)

	for _, fm := range c.mapping.FieldMappings {
		value, err := c.extractProtoValue(srcReflect, fm.SourceFieldNumbers)
		if err != nil {
			return nil, fmt.Errorf("failed to extract %s: %w", fm.ProjectedFieldName, err)
		}
		result[fm.ProjectedFieldNumber] = value
	}

	return result, nil
}

// extractValue navigates the field path and returns the Go value
func (c *Converter) extractValue(msg protoreflect.Message, fieldNumbers []int32) (any, error) {
	current := msg

	for i, fieldNum := range fieldNumbers {
		fd := current.Descriptor().Fields().ByNumber(protoreflect.FieldNumber(fieldNum))
		if fd == nil {
			return nil, fmt.Errorf("field number %d not found", fieldNum)
		}

		if i < len(fieldNumbers)-1 {
			// Intermediate field - must be a message, descend into it
			if fd.Kind() != protoreflect.MessageKind {
				return nil, fmt.Errorf("field %d is not a message but path continues", fieldNum)
			}
			fieldValue := current.Get(fd)
			if !fieldValue.Message().IsValid() {
				// Field is not set, return nil/zero value
				return nil, nil
			}
			current = fieldValue.Message()
		} else {
			// Terminal field - extract the value
			return protoValueToGo(current.Get(fd), fd), nil
		}
	}

	return nil, fmt.Errorf("empty field path")
}

// extractProtoValue navigates the field path and returns the protoreflect.Value
func (c *Converter) extractProtoValue(msg protoreflect.Message, fieldNumbers []int32) (protoreflect.Value, error) {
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
			current = current.Get(fd).Message()
		} else {
			// Terminal field - return the value
			return current.Get(fd), nil
		}
	}

	return protoreflect.Value{}, fmt.Errorf("empty field path")
}

// protoValueToGo converts a protoreflect.Value to a Go value
func protoValueToGo(v protoreflect.Value, fd protoreflect.FieldDescriptor) any {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return v.Bool()
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return int32(v.Int())
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return v.Int()
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return uint32(v.Uint())
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return v.Uint()
	case protoreflect.FloatKind:
		return float32(v.Float())
	case protoreflect.DoubleKind:
		return v.Float()
	case protoreflect.StringKind:
		return v.String()
	case protoreflect.BytesKind:
		return v.Bytes()
	case protoreflect.EnumKind:
		return v.Enum()
	case protoreflect.MessageKind:
		return v.Message().Interface()
	default:
		return v.Interface()
	}
}

// ConvertToDynamicMessage takes a source proto message and the projected proto schema,
// and returns an actual proto.Message (dynamicpb.Message) that can be serialized.
func (c *Converter) ConvertToDynamicMessage(source proto.Message, projectedProtoSchema string) (proto.Message, error) {
	// Parse the projected proto schema to get the message descriptor
	msgDesc, err := parseProtoSchema(projectedProtoSchema, c.mapping.ProjectedMessageName)
	if err != nil {
		return nil, fmt.Errorf("failed to parse projected schema: %w", err)
	}

	// Create a dynamic message
	dynMsg := dynamicpb.NewMessage(msgDesc)

	// Get the values from the source
	protoValues, err := c.ConvertToProtoValues(source)
	if err != nil {
		return nil, fmt.Errorf("failed to extract values: %w", err)
	}

	// Set each field on the dynamic message
	fields := msgDesc.Fields()
	for fieldNum, value := range protoValues {
		fd := fields.ByNumber(protoreflect.FieldNumber(fieldNum))
		if fd == nil {
			return nil, fmt.Errorf("field number %d not found in projected schema", fieldNum)
		}
		if value.IsValid() {
			dynMsg.Set(fd, value)
		}
	}

	return dynMsg, nil
}

// parseProtoSchema parses a proto schema string and returns the message descriptor
func parseProtoSchema(protoContent string, messageName string) (protoreflect.MessageDescriptor, error) {
	// Create a resolver that provides the proto content
	accessor := protocompile.SourceAccessorFromMap(map[string]string{
		"projected.proto": protoContent,
	})

	// Parse the proto file
	handler := reporter.NewHandler(nil)
	ast, err := parser.Parse("projected.proto", strings.NewReader(protoContent), handler)
	if err != nil {
		return nil, fmt.Errorf("failed to parse proto: %w", err)
	}
	_ = ast // We need the compiled descriptor, not just AST

	// Compile to get full descriptors
	compiler := protocompile.Compiler{
		Resolver: protocompile.WithStandardImports(&protocompile.SourceResolver{
			Accessor: accessor,
		}),
	}

	files, err := compiler.Compile(context.Background(), "projected.proto")
	if err != nil {
		return nil, fmt.Errorf("failed to compile proto: %w", err)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no files compiled")
	}

	// Find the message descriptor
	msgDesc := files[0].Messages().ByName(protoreflect.Name(messageName))
	if msgDesc == nil {
		return nil, fmt.Errorf("message %s not found in schema", messageName)
	}

	return msgDesc, nil
}

// GetMapping returns the underlying mapping
func (c *Converter) GetMapping() *pb.ProjectionMapping {
	return c.mapping
}

// SourceMessageName returns the source message name
func (c *Converter) SourceMessageName() string {
	return c.mapping.SourceMessageName
}

// ProjectedMessageName returns the projected message name
func (c *Converter) ProjectedMessageName() string {
	return c.mapping.ProjectedMessageName
}
