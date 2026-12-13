package store

// Records use Unix seconds and the existing SQLite column names.
type Admin struct {
	ID           int    `gorm:"primaryKey;autoIncrement:false;check:id = 1"`
	Username     string `gorm:"not null"`
	PasswordSalt []byte `gorm:"not null"`
	PasswordHash []byte `gorm:"not null"`
	TOTP         []byte `gorm:"column:totp"`
	LastCounter  int64  `gorm:"not null;default:-1"`
}

func (Admin) TableName() string { return "admin" }

type SetupCode struct {
	ID      int    `gorm:"primaryKey;autoIncrement:false;check:id = 1"`
	Digest  []byte `gorm:"not null"`
	Expires int64  `gorm:"not null"`
}

func (SetupCode) TableName() string { return "setup_code" }

type Session struct {
	Digest       []byte `gorm:"primaryKey"`
	Expires      int64  `gorm:"not null"`
	PendingTOTP  []byte `gorm:"column:pending_totp"`
	PendingUntil *int64
}

type Project struct {
	Backups BackupSettings `gorm:"embedded;embeddedPrefix:backup_" json:"backups"`

	SkipArtifactChecks bool   `gorm:"not null;default:false" json:"-"`
	ArtifactScript     string `gorm:"not null;default:''" json:"-"`
	ArtifactScriptSHA  string `gorm:"not null;default:''" json:"artifactScriptSHA256,omitempty"`
	Slug               string `gorm:"primaryKey" json:"slug"`
	Name               string `gorm:"not null" json:"name"`
	Target             string `gorm:"not null" json:"target"`
	APKPackage         string `gorm:"column:apk_package;not null;default:''" json:"apkPackage,omitempty"`
	APKCertificate     string `gorm:"column:apk_certificate;not null;default:''" json:"apkCertificate,omitempty"`
	PrivateKey         []byte `json:"-"`
	PublicKey          []byte `json:"-"`
	SigningRevokedAt   *int64 `json:"signingRevokedAt,omitempty"`
	ArchivedAt         *int64 `json:"archivedAt"`
	Created            int64  `gorm:"not null" json:"-"`
}

type Credential struct {
	ID         string   `gorm:"primaryKey;index:credentials_project,priority:4" json:"id"`
	Project    string   `gorm:"not null;index:credentials_project,priority:1" json:"-"`
	ProjectRef *Project `gorm:"foreignKey:Project;references:Slug" json:"-"`
	Kind       string   `gorm:"not null;check:kind IN ('client', 'upload');index:credentials_project,priority:2" json:"-"`
	Name       string   `gorm:"not null" json:"name"`
	Note       string   `gorm:"not null;default:''" json:"note"`
	CIPlatform string   `gorm:"not null;default:''" json:"ciPlatform,omitempty"`
	LastUsed   *int64   `json:"lastUsed"`
	ReplacesID string   `gorm:"not null;default:'';index" json:"replacesId,omitempty"`
	Digest     []byte   `gorm:"not null;unique" json:"-"`
	Created    int64    `gorm:"not null;index:credentials_project,priority:3,sort:desc" json:"created"`
	Revoked    *int64   `json:"revoked"`
	HiddenAt   *int64   `json:"-"`

	// Populated only for the client credential list.
	BackupCount int `gorm:"-" json:"backupCount,omitempty"`
}

type Release struct {
	ArtifactName       string   `gorm:"not null;default:''" json:"artifactName,omitempty"`
	DraftRevision      string   `gorm:"not null;default:''" json:"draftRevision,omitempty"`
	UploadedAt         *int64   `json:"uploadedAt,omitempty"`
	LastDownloadedAt   *int64   `json:"lastDownloadedAt"`
	SigningFingerprint string   `gorm:"not null;default:''" json:"signingFingerprint,omitempty"`
	WithdrawalReason   string   `gorm:"not null;default:''" json:"withdrawalReason,omitempty"`
	ArtifactCheck      string   `gorm:"not null;default:''" json:"-"`
	Project            string   `gorm:"primaryKey;not null;uniqueIndex:release_build,priority:1;index:releases_available,priority:1" json:"-"`
	ProjectRef         *Project `gorm:"foreignKey:Project;references:Slug" json:"-"`
	Tag                string   `gorm:"primaryKey;not null" json:"tag"`
	Build              int      `gorm:"not null;uniqueIndex:release_build,priority:2;index:releases_available,priority:3,sort:desc" json:"build"`
	Notes              string   `gorm:"not null" json:"notes"`
	Digest             string   `gorm:"not null;default:''" json:"sha256"`
	MD5                string   `gorm:"not null;default:''" json:"md5,omitempty"`
	Size               int64    `gorm:"not null;default:0" json:"size"`
	Created            int64    `gorm:"not null" json:"created"`
	Published          *int64   `json:"published"`
	Withdrawn          *int64   `gorm:"index:releases_available,priority:2" json:"withdrawn"`
	Manifest           []byte   `json:"-"`
	Signature          []byte   `json:"-"`
	Source             string   `gorm:"not null" json:"source"`
	CIPlatform         string   `gorm:"not null;default:''" json:"ciPlatform,omitempty"`

	GitHubArtifact *GitHubArtifact `gorm:"serializer:json;type:text" json:"githubArtifact,omitempty"`
}

type ReleaseShare struct {
	ID         string   `gorm:"primaryKey" json:"id"`
	Project    string   `gorm:"not null;index:release_shares_release,priority:1" json:"-"`
	Tag        string   `gorm:"not null;index:release_shares_release,priority:2" json:"-"`
	ReleaseRef *Release `gorm:"belongsTo:Release;foreignKey:Project,Tag;references:Project,Tag" json:"-"`
	CodeDigest []byte   `json:"-"`
	Created    int64    `gorm:"not null;index:release_shares_release,priority:3,sort:desc" json:"created"`
	Expires    *int64   `json:"expires"`
	Revoked    *int64   `json:"revoked"`
}
