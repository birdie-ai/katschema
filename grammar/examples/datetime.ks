{
	"created_at": (datetime),
	"deleted_at": (datetime, optional),
	"expires_at": (datetime, len(x) <= 20),
	"epoch": (datetime, x in ["1970-01-01T00:00:00Z"]),
	"history": [(datetime)]
}
