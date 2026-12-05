//! Schemas the derive can't write the way the contract does.

use serde::Serialize;
use utoipa::openapi::content::ContentBuilder;
use utoipa::openapi::response::{Response, ResponseBuilder};
use utoipa::openapi::schema::{Schema, SchemaType, Type};
use utoipa::openapi::{Ref, RefOr};
use utoipa::{PartialSchema, ToSchema};

/// An inline string enum with a description. The derive writes a described
/// inline enum as an `allOf` of the enum and an object carrying the
/// description, and `schema_with` drops the field's doc comment, so the
/// description comes in here.
pub fn described_enum<E: PartialSchema>(description: &str) -> RefOr<Schema> {
    let mut schema = E::schema();
    if let RefOr::T(Schema::Object(object)) = &mut schema {
        object.description = Some(description.to_owned());
    }
    schema
}

/// A string enum that may be null, as one schema typed both string and null
/// beside the values. The derive writes `Option<Enum>` as a `oneOf` of the
/// enum and null, which clients read as another type, and `schema_with`
/// drops the field's doc comment, so the description comes in here.
pub fn nullable_enum<E: PartialSchema>(description: Option<&str>) -> RefOr<Schema> {
    let mut schema = E::schema();
    if let RefOr::T(Schema::Object(object)) = &mut schema {
        object.schema_type = SchemaType::from_iter([Type::String, Type::Null]);
        // A value outside `enum` is invalid whatever the type says, so null
        // is one of the values too.
        if let Some(values) = &mut object.enum_values {
            values.push(serde_json::Value::Null);
        }
        object.description = description.map(str::to_owned);
    }
    schema
}

/// A string enum with its `Default` as the schema's default. The derive only
/// sets a default beside an inline enum by wrapping it in an `allOf`.
pub fn enum_with_default<E: PartialSchema + Serialize + Default>() -> RefOr<Schema> {
    let mut schema = E::schema();
    if let RefOr::T(Schema::Object(object)) = &mut schema {
        object.default = serde_json::to_value(E::default()).ok();
    }
    schema
}

/// A shared answer, `name` in the contract's responses: a `T` as JSON,
/// described for people. The derive writes one only from a type holding a
/// `T`, which nothing would build.
pub fn json_response<'r, T: ToSchema>(
    name: &'r str,
    description: &str,
) -> (&'r str, RefOr<Response>) {
    let content = ContentBuilder::new()
        .schema(Some(Ref::from_schema_name(T::name())))
        .build();
    let response = ResponseBuilder::new()
        .description(description)
        .content("application/json", content)
        .build();
    (name, RefOr::T(response))
}
