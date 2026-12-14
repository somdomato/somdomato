package admin

// Classes compartilhadas pelas tabelas do admin (/admin/musicas,
// /admin/pedidos, /admin/envios), para que todas tenham a mesma aparência,
// densidade e comportamento responsivo.
//
// Padrão de responsividade: a primeira coluna (tblMainTd) ocupa toda a
// largura sobrando e trunca o texto (max-w-0 + w-full); as demais colunas
// ficam no tamanho do conteúdo e somem em telas menores (hidden
// sm:table-cell etc.), com a informação delas repetida em uma linha
// secundária dentro da primeira coluna — assim a tabela nunca precisa de
// scroll horizontal no celular.
const (
	tblMeta   = "mt-4 flex flex-wrap items-center justify-between gap-2 text-xs text-neutral-500"
	tblWrap   = "mt-2 overflow-x-auto rounded-xl border border-white/10 bg-surface-raised"
	tbl       = "w-full text-left text-sm"
	tblHead   = "border-b border-white/10 bg-white/[0.02] text-[10px] font-semibold uppercase tracking-wider text-neutral-500"
	tblTh     = "whitespace-nowrap px-3 py-2 font-semibold"
	tblBody   = "divide-y divide-white/5"
	tblRow    = "group transition-colors hover:bg-white/[0.03]"
	tblTd     = "whitespace-nowrap px-3 py-1.5"
	tblMainTd = "w-full max-w-0 px-3 py-1.5"
	tblNum    = "text-right tabular-nums"
	tblEmpty  = "px-3 py-8 text-center text-sm text-neutral-500"
	tblCover  = "cover h-8 w-8 shrink-0 rounded-md ring-1 ring-white/10"
	tblTitle  = "truncate text-[13px] font-medium leading-tight text-neutral-100"
	tblSub    = "mt-0.5 flex min-w-0 items-center gap-1.5 text-xs leading-tight text-neutral-400"
	tblBadge  = "inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium leading-none ring-1 ring-inset"

	// actionBtn é a base dos botões de ação (ícones) de cada linha; um
	// pouco maior no celular, onde é tocado com o dedo.
	actionBtn = "inline-flex h-8 w-8 items-center justify-center rounded-lg text-neutral-400 transition focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/50 sm:h-7 sm:w-7"
	// actionSlot ocupa o lugar de um botão ausente, mantendo as ações
	// alinhadas entre as linhas.
	actionSlot = "inline-block h-8 w-8 sm:h-7 sm:w-7"

	pagerWrap = "mt-3 flex items-center justify-center gap-3 text-sm"
	pagerBtn  = "rounded-lg bg-surface-raised px-3 py-1 hover:bg-white/10"
	pagerOff  = "rounded-lg px-3 py-1 text-neutral-600"
	pagerInfo = "text-xs text-neutral-400"

	// pagerNum é um número de página do paginador numerado (/admin/musicas);
	// pagerNumOn marca a página atual.
	pagerNum   = "inline-flex h-7 min-w-7 items-center justify-center rounded-lg px-1.5 text-xs tabular-nums text-neutral-300 transition hover:bg-white/10 hover:text-white"
	pagerNumOn = "bg-brand-600/25 font-semibold text-brand-200 ring-1 ring-inset ring-brand-500/40 hover:bg-brand-600/25"
)
