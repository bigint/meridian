use super::RegistryError;

#[derive(Debug)]
pub(in crate::build) struct ImageRef {
    pub repository: String,
    pub tag: String,
}

impl ImageRef {
    pub(in crate::build) fn parse(image: &str) -> Result<Self, RegistryError> {
        let bad = || RegistryError::Reference(image.to_owned());
        let (_registry, rest) = image.split_once('/').ok_or_else(bad)?;
        let (repository, tag) = rest.rsplit_once(':').ok_or_else(bad)?;
        check_repository(repository).map_err(|_| bad())?;
        check_tag(tag).map_err(|_| bad())?;
        Ok(Self {
            repository: repository.to_owned(),
            tag: tag.to_owned(),
        })
    }
}

pub(super) fn check_repository(name: &str) -> Result<(), RegistryError> {
    let component = |part: &str| {
        let bytes = part.as_bytes();
        !bytes.is_empty()
            && bytes.first().is_some_and(u8::is_ascii_alphanumeric)
            && bytes.last().is_some_and(u8::is_ascii_alphanumeric)
            && bytes
                .iter()
                .all(|b| b.is_ascii_digit() || b.is_ascii_lowercase() || b"._-".contains(b))
    };
    if name.len() <= 255 && name.split('/').all(component) {
        Ok(())
    } else {
        Err(RegistryError::Repository(name.to_owned()))
    }
}

pub(super) fn check_tag(tag: &str) -> Result<(), RegistryError> {
    let bytes = tag.as_bytes();
    let ok = (1..=128).contains(&bytes.len())
        && bytes.first().is_some_and(|b| *b != b'.' && *b != b'-')
        && bytes
            .iter()
            .all(|b| b.is_ascii_alphanumeric() || b"_.-".contains(b));
    if ok {
        Ok(())
    } else {
        Err(RegistryError::Tag(tag.to_owned()))
    }
}

pub(in crate::build) fn sha256_hex(digest: &str) -> Result<&str, RegistryError> {
    digest
        .strip_prefix("sha256:")
        .filter(|hex| {
            hex.len() == 64
                && hex
                    .bytes()
                    .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
        })
        .ok_or_else(|| RegistryError::Digest(digest.to_owned()))
}
