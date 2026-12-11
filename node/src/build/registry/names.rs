use super::RegistryError;

#[derive(Debug)]
pub(in crate::build) struct ImageRef {
    pub repository: String,
    pub tag: String,
}

impl ImageRef {
    /// `registry/repository:tag`.
    pub(in crate::build) fn parse(image: &str) -> Result<Self, RegistryError> {
        let (repository, tag) = image
            .split_once('/')
            .and_then(|(_registry, rest)| rest.rsplit_once(':'))
            .ok_or_else(|| RegistryError::Reference(image.to_owned()))?;
        Ok(Self {
            repository: repository.to_owned(),
            tag: tag.to_owned(),
        })
    }
}
