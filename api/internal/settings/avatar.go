package settings

import "context"

// KeyDefaultAvatar guarda o arquivo da imagem de quem não tem avatar (ver
// /admin/avatares); vazio ou ausente = inicial do apelido.
const KeyDefaultAvatar = "default_avatar"

func (s *Store) GetDefaultAvatar(ctx context.Context) (string, error) {
	file, _, err := s.get(ctx, KeyDefaultAvatar)
	return file, err
}

func (s *Store) SetDefaultAvatar(ctx context.Context, file string) error {
	return s.set(ctx, KeyDefaultAvatar, file)
}
