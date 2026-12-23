package model

type FileRef struct {
	ModelID   string
	VersionID string
	BuildID   string
}

type PendingFile struct {
	OrganizationID string
	SHA256         string
	Object         string
	DataKey        string
	Location       string
	Canceled       bool
}

func (f FileRef) validVersion() bool {
	return ValidID(f.ModelID) && ValidID(f.VersionID)
}

func (f FileRef) valid() bool {
	return f.validVersion() && ValidID(f.BuildID)
}

func (f FileRef) objectKey(organizationID, object string) string {
	return objectKey(organizationID, f.VersionID, object)
}

func (p PendingFile) stored() bool {
	return p.Object != ""
}

func objectKey(organizationID, versionID, object string) string {
	return OrganizationPrefix(organizationID) + "versions/" + versionID + "/build/" + object
}

func OrganizationPrefix(organizationID string) string {
	return "orgs/" + organizationID + "/"
}
