use uuid::Uuid;

pub(crate) fn parse(id: &str) -> Option<Uuid> {
    Uuid::try_parse(id).ok().filter(|u| u.to_string() == id)
}
