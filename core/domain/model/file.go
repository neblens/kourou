package model

import "context"

const (
	FileArchive = "archive"
	FileBuild   = "build"
)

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

func (f FileRef) ID() string {
	if f.BuildID != "" {
		return f.BuildID
	}
	return f.VersionID
}

func (f FileRef) valid() bool {
	return validID(f.ModelID) && validID(f.VersionID) && (f.BuildID == "" || validID(f.BuildID))
}

func (f FileRef) Kind() string {
	if f.BuildID != "" {
		return FileBuild
	}
	return FileArchive
}

func (f FileRef) objectKey(organisationID, object string) string {
	return objectKey(organisationID, f.VersionID, f.Kind(), object)
}

func (p PendingFile) stored() bool {
	return p.Object != ""
}

func storedFile(ctx context.Context, repo Repository, organisationID string, f FileRef) (File, string, error) {
	if !f.valid() {
		return File{}, "", ErrNotFound
	}
	if f.Kind() == FileBuild {
		b, err := repo.Build(ctx, organisationID, f)
		return File{Size: b.Size, SHA256: b.SHA256}, b.Object, err
	}
	v, err := repo.Version(ctx, organisationID, f.ModelID, f.VersionID)
	return File{Size: v.Size, SHA256: v.SHA256}, v.Object, err
}

func objectKey(organisationID, versionID, file, object string) string {
	return "orgs/" + organisationID + "/versions/" + versionID + "/" + file + "/" + object
}
