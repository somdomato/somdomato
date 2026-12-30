package rbac

// Permission — porta de src/lib/permissions.ts. Os valores atribuídos por
// papel vivem na tabela `role_permissions` (seed em migration 0001); esta
// lista é usada para validar entradas e rotular a UI do admin.
type Permission string

const (
	PermSongsEditTags  Permission = "songs:edit_tags"
	PermSongsEditFile  Permission = "songs:edit_file"
	PermSongsDelete    Permission = "songs:delete"
	PermRequestsManage Permission = "requests:manage"
	PermJinglesManage  Permission = "jingles:manage"
	PermLogsView       Permission = "logs:view"
	PermUsersManage    Permission = "users:manage"
	PermStatsView      Permission = "stats:view"
	PermUploadsManage  Permission = "uploads:manage"
	PermSiteManage     Permission = "site:manage"
	PermBansManage     Permission = "bans:manage"
)

var AllPermissions = []Permission{
	PermSongsEditTags, PermSongsEditFile, PermSongsDelete, PermRequestsManage,
	PermJinglesManage, PermLogsView, PermUsersManage, PermStatsView, PermUploadsManage,
	PermSiteManage, PermBansManage,
}

var PermissionLabels = map[Permission]string{
	PermSongsEditTags:  "Editar Tags",
	PermSongsEditFile:  "Editar Arquivo",
	PermSongsDelete:    "Apagar Música",
	PermRequestsManage: "Gerenciar Pedidos",
	PermJinglesManage:  "Gerenciar Vinhetas",
	PermLogsView:       "Ver Logs",
	PermUsersManage:    "Gerenciar Usuários",
	PermStatsView:      "Ver Estatísticas",
	PermUploadsManage:  "Gerenciar Envios",
	PermSiteManage:     "Gerenciar Página Inicial",
	PermBansManage:     "Banir Acessos",
}

type Role string

const (
	RoleUser       Role = "user"
	RoleLocutor    Role = "locutor"
	RoleModerator  Role = "moderator"
	RoleAdmin      Role = "admin"
	RoleSuperAdmin Role = "super_admin"
)

var AllRoles = []Role{RoleUser, RoleLocutor, RoleModerator, RoleAdmin, RoleSuperAdmin}

var AdminRoles = map[Role]bool{
	RoleLocutor: true, RoleModerator: true, RoleAdmin: true, RoleSuperAdmin: true,
}

var RoleLabels = map[Role]string{
	RoleUser:       "Ouvinte",
	RoleLocutor:    "Locutor",
	RoleModerator:  "Moderador",
	RoleAdmin:      "Admin",
	RoleSuperAdmin: "Super Admin",
}

func IsValidRole(r string) bool {
	for _, v := range AllRoles {
		if string(v) == r {
			return true
		}
	}
	return false
}

func IsAdminRole(r string) bool {
	return AdminRoles[Role(r)]
}

var roleRank = map[Role]int{
	RoleUser: 0, RoleLocutor: 1, RoleModerator: 2, RoleAdmin: 3, RoleSuperAdmin: 4,
}

// CanAssign diz se quem tem o papel actor pode dar o papel role, ou mudar
// alguém que já o tem: só até o próprio nível. Sem isto, qualquer papel com
// users:manage criaria um Super Admin.
func CanAssign(actor, role string) bool {
	a, okActor := roleRank[Role(actor)]
	r, okRole := roleRank[Role(role)]
	return okActor && okRole && r <= a
}

// CanEditPermissions diz se actor pode mudar as permissões do papel role: o
// Super Admin, de todos; os demais, só de papéis abaixo do seu.
func CanEditPermissions(actor, role string) bool {
	return actor == string(RoleSuperAdmin) || (actor != role && CanAssign(actor, role))
}
