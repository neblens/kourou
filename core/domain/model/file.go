package model

type FileRef struct {
	ModelID   string
	VersionID string
	BuildID   string
}

type PendingFile struct {
	OrganisationID string
	SHA256         string
	Object         string
	Cancelled      bool
}

func (f FileRef) valid() bool {
	return validID(f.ModelID) && validID(f.VersionID) && validID(f.BuildID)
}

func (f FileRef) objectKey(organisationID, object string) string {
	return objectKey(organisationID, f.VersionID, object)
}

func (p PendingFile) stored() bool {
	return p.Object != ""
}

func objectKey(organisationID, versionID, object string) string {
	return "orgs/" + organisationID + "/versions/" + versionID + "/build/" + object
}
