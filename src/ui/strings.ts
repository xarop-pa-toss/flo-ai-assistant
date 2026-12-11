/**
 * European Portuguese interface strings.
 *
 * One frozen object holds every caption the household can see, so the text is
 * not scattered across components. Flo's interface language is Portuguese;
 * there is no runtime locale negotiation and no second language. The language
 * Flo speaks is chosen server-side and is not affected by this module.
 *
 * Placeholders use `{name}` and are filled with `fmt`. Wire values such as
 * frame `type`s, error `code`s, model ids, tool ids and the `FLO` wordmark are
 * never translated.
 */
export const pt = Object.freeze({
  app: {
    title: "Assistente Flo",
    startFailed:
      'A Flo não conseguiu iniciar: falta o elemento <div id="root"> no index.html.',
    guest: "convidado",
    member: "membro",
  },

  common: {
    flo: "Flo",
    you: "Tu",
    toolFallback: "ferramenta",
    codeLabel: "código",
    requestLabel: "pedido",
    dismissNotice: "Fechar aviso",
  },

  avatar: {
    frames: {
      base: "Em repouso / Sorriso",
      talk_mid: "Falar (Médio)",
      talk_open: "Falar (Aberto)",
      talk_o: "Falar (O)",
      listening: "A ouvir / Piscar",
      thinking: "A pensar",
      // The metal flipbook is an easter egg: the labels only ever appear in the
      // developer frame preview, never in normal use.
      metal_1: "Metal 1",
      metal_2: "Metal 2",
      metal_3: "Metal 3",
      metal_4: "Metal 4",
      metal_5: "Metal 5",
      prodigy_base: "Prodigy (base)",
      prodigy_talk_mid: "Prodigy (falar)",
      prodigy_talk_open: "Prodigy (grito)",
    },
    status: {
      previewing: "A pré-visualizar: {label}",
      connecting: "A ligar…",
      speaking: "A falar",
      thinking: "A pensar…",
      listening: "A ouvir",
      idle: "Toca no microfone para falar",
    },
    startListening: "Começar a ouvir",
    stopListening: "Parar de ouvir",
  },

  controls: {
    hub: "[ serviços ]",
    hubAria: "Sites desta casa",
    usage: "[ utilização ]",
    usageAria: "Utilização da casa",
    settings: "[ definições ]",
    settingsAria: "Definições do operador",
    sound: "[ som ]",
    soundAria: "Escolher a saída de som deste dispositivo",
    music: "[ música ]",
    musicAria: "Gerir a música da casa",
    lock: "[ bloquear ]",
    lockAria: "Bloquear sessão",
    menu: "[ ações ]",
    menuAria: "Ações da sessão",
    enablePlayback: "Toca no avatar para ativar a reprodução.",
    micListen: "Ouvir",
    micStop: "Parar de ouvir",
    micListenAria: "Ouvir pelo microfone",
    micStopAria: "Parar de ouvir",
    chatOpenAria: "Mostrar conversa",
    chatCloseAria: "Esconder conversa",
    chatOpenTitle: "Abrir conversa de texto",
    chatCloseTitle: "Esconder conversa de texto",
  },

  hub: {
    title: "serviços",
    aria: "Serviços da casa",
    closeAria: "Fechar serviços",
    filter: "filtrar…",
    filterAria: "Filtrar serviços",
    none: "A lista de serviços está vazia.",
    empty: "Nada corresponde ao filtro.",
    refresh: "atualizar",
    refreshAria: "Procurar serviços novos no caddy",
    refreshing: "a procurar…",
    refreshFailed: "o caddy não respondeu · a lista anterior continua",
    oneService: "1 serviço",
    manyServices: "{count} serviços",
    hint: "Enter abre o primeiro · abre num separador novo",
  },

  live: {
    /**
     * Live audio is billed per second, so an open microphone that hears nothing
     * closes itself. The notice explains why the session ended by itself.
     */
    idleClosed:
      "Desliguei o microfone: não ouvi nada durante 30 segundos. Toca em ouvir para continuar.",
  },

  chat: {
    title: "Texto e fotogramas",
    closeAria: "Fechar a conversa",
    guestNotice: "convidado · conversa não guardada",
    framesHeading: "Fotogramas de expressão",
    autoAnimate: "Animação automática",
    empty: "Fala com a Flo pelo microfone ou escreve uma nota curta abaixo.",
    dismissError: "Fechar erro",
    placeholder: "Escreve à Flo…",
    sendAria: "Enviar mensagem",
  },

  sound: {
    title: "saída de som",
    aria: "Saída de som deste dispositivo",
    closeAria: "Fechar a saída de som",
    deviceLabel: "tocar em",
    systemDefault: "Predefinido do sistema",
    refresh: "[ procurar ]",
    refreshing: "[ a procurar… ]",
    hint:
      "Vale só para este navegador. As colunas internas e o Bluetooth são escolhidos aqui, " +
      "ou no sistema, quando a lista não aparece.",
    unsupported:
      "Este navegador não deixa escolher a saída de som; usa o seletor do sistema.",
    unavailable: "Não foi possível listar as saídas deste dispositivo.",
  },
  music: {
    label: "música",
    listAria: "Resultados de música",
    recentAria: "Música tocada recentemente",
    listen: "[ ouvir ]",
    listenAria: "Ouvir {label}",
    favourite: "[ favorito ]",
    favouriteAria: "Guardar {label} nos favoritos",
    remove: "[ remover ]",
    removeAria: "Remover {label} dos favoritos",
    requesting: "A pedir…",
    favouriteFailed: "Não consegui guardar o favorito.",
    nowPlaying: "A dar: {artist} — {title}",
    nowPlayingTitle: "A dar: {title}",
    nowPlayingUnsupported: "Não sei o que está a dar nesta fonte.",
    noticeAria: "Volume da música",
    gainNotice: "A música está a {current}%. Uso os {default}% por omissão?",
    gainJump: "De {current}% para {next}%. Aplico?",
    useDefault: "[ usar {default}% ]",
    applyGain: "[ aplicar {next}% ]",
    keepCurrent: "[ manter {current}% ]",
    countdown: "{seconds}…",
    countdownAria: "Faltam {seconds} segundos",
    volumeAria: "Volume da música",
    volumeValue: "{percent} por cento",
    stop: "[ parar ]",
    stopAria: "Parar a música",
    error: "Não consigo tocar música agora.",
    library: "biblioteca",
    libraryCount: "biblioteca ({total})",
    upload: "[ carregar ]",
    uploading: "a carregar…",
    empty: "sem ficheiros na biblioteca",
    delete: "[ apagar ]",
    deleteAria: "Apagar {title}",
    deleteConfirm: "apagar?",
    confirmYes: "sim",
    confirmNo: "não",
    favourites: "favoritos",
    refresh: "atualizar",
    expand: "mostrar biblioteca",
    collapse: "esconder biblioteca",
    tooLarge: "O ficheiro é maior do que o limite.",
    badType: "Este formato de áudio não é suportado.",
    uploadsDisabled: "O envio de ficheiros está desligado.",
    notFound: "Esse tema já não existe na biblioteca.",
    unknownSource: "Essa estação não está configurada.",
    panelTitle: "música",
    panelAria: "Música da casa",
    panelCloseAria: "Fechar a música",
    nowPlayingHeading: "a tocar",
    nothingPlaying: "nada a tocar",
    untitled: "sem título",
    stationCaption: "estação de rádio",
    stationsHeading: "estação ({total})",
    noStations: "sem estações configuradas",
    currentStation: "a dar agora",
    radioFallback: "RÁDIO",
    radioPtHeading: "RÁDIO PT",
    somafmHeading: "SOMA FM",
    libraryHeading: "BIBLIOTECA",
    stationCount: "{total} estações",
    artistCount: "{total} artistas",
    trackCount: "{total} faixas",
    expandSection: "Mostrar {label}",
    collapseSection: "Esconder {label}",
    artistLabel: "artista",
    albumLabel: "álbum",
    unknownArtist: "sem artista",
    unknownAlbum: "sem álbum",
  },

  confirmation: {
    required: "confirmação necessária",
    fallbackPrompt: "Continuar com esta ação?",
    sending: "a enviar · à espera da Flo",
    hint: "esc cancela · tab confirma",
    cancel: "[ cancelar ]",
    confirm: "[ confirmar ]",
  },

  lock: {
    heading: "Quem está a iniciar sessão?",
    pinFor: "PIN de {name}",
    chooseMember: "Escolhe primeiro um membro",
    retry: "[ tentar de novo ]",
  },

  pin: {
    empty: "[ introduz o PIN ]",
    caption: "PIN · 4–12 dígitos",
    progress: "{entered} de {total} dígitos introduzidos",
    keypadAria: "Teclado do PIN",
    digitAria: "Dígito {digit}",
    deleteAria: "Apagar o último dígito",
    submitAria: "Introduzir PIN",
  },

  identity: {
    aria: "Escolhe quem está a iniciar sessão",
    household: "Casa",
    sessionMinutes: "{ttl} min de sessão",
    checking: "a verificar a sessão…",
    unavailable: "Lista da casa indisponível. Tenta de novo.",
    none: "Não há membros da casa configurados.",
    guest: "Continuar como convidado",
    guestHint: "limitado · sem histórico",
    mode: "Modo",
    modeAria: "Modo de conversa",
    modes: {
      dialogue: "diálogo",
      open: "aberto",
    },
    hints: {
      dialogue:
        "Uma pessoa de cada vez; a Flo pergunta quem fala antes de agir.",
      open: "Todos podem falar; cada pessoa autoriza as suas ações privadas.",
    },
  },

  usage: {
    aria: "Utilização da casa",
    title: "utilização",
    closeAria: "Fechar o painel de utilização",
    window: "[ {days}d ]",
    loading: "a carregar…",
    guestForbidden: "os convidados não veem os números da casa.",
    unavailable: "indisponível",
    fallbackError: "falha na telemetria",
    totals: "eventos {total} · casa {household} · convidados {guests}",
    windowLine: "janela de {days}d desde {start}",
    totalsAria: "Totais da janela",
    perDayAria: "Utilização por dia",
    perModelAria: "Utilização por modelo",
    perToolAria: "Utilização por ferramenta",
    errorsAria: "Erros",
    errorsHeading: "erros",
    generated: "gerado em {timestamp}",
    none: "(nada)",
    headers: {
      day: "dia",
      events: "eventos",
      input: "entrada",
      output: "saída",
      latency: "p50 / p95",
      model: "modelo",
      tool: "ferramenta",
      failures: "falhas",
      code: "código",
    },
  },

  settings: {
    aria: "Definições do operador",
    title: "definições",
    closeAria: "Fechar o painel de definições",
    sectionsAria: "Secções das definições",
    sectionModel: "[ modelo ]",
    sectionUsage: "[ utilização ]",
    sectionMusic: "[ música ]",
    loading: "a carregar…",
    unavailable: "indisponível",
    fallbackError: "falha nas definições",
    providerHeading: "fornecedor",
    providerAria: "Fornecedor de modelos",
    providers: {
      opencode: "OpenCode Go",
      gemini: "Gemini",
    },
    planHeading: "plano",
    planAria: "Plano do fornecedor",
    monthly: "{amount}/mês",
    modelHousehold: "casa",
    modelGuest: "convidados",
    modelHouseholdAria: "Modelo da casa",
    modelGuestAria: "Modelo dos convidados",
    modelOption: "{name} · {price} · {context} k tokens",
    planOption: "{name} · {price}",
    keyHeading: "chave",
    keyConfigured: "chave configurada",
    keyPlaceholder: "cola a chave do fornecedor",
    keyAria: "Chave do fornecedor",
    keyReplace: "[ substituir chave ]",
    keySave: "[ guardar chave ]",
    keySaving: "a guardar…",
    keySaved: "chave guardada",
    fallbackHeading: "cadeia de recurso",
    fallbackHint: "usada por esta ordem quando o modelo escolhido falha.",
    fallbackBanner: "modelo {from} indisponível — a usar {to}",
    fallbackReason: "motivo: {reason}",
    gaugeFiveHour: "5 h",
    gaugeWeek: "semana",
    gaugeMonth: "mês",
    gaugeValue: "{used} de {limit} · {percent}%",
    gaugeAria: "Consumo de {label}",
    usageHeading: "despesa por dia",
    usageRowsAria: "Despesa por dia e modelo",
    planLine: "plano {plan} · {amount}/mês",
    usageTotals: "total {requests} pedidos · {amount}",
    usageRefresh: "[ atualizar ]",
    usageRefreshAria: "Atualizar a utilização",
    asOf: "a partir de {timestamp}",
    none: "(nada)",
    headers: {
      day: "dia",
      model: "modelo",
      requests: "pedidos",
      cost: "custo",
      total: "total",
    },
    elevation: {
      heading: "desbloquear definições",
      caption: "PIN",
      hint: "A sessão de operador expira ao fim de alguns minutos.",
      busy: "a desbloquear…",
      failed: "Não foi possível desbloquear as definições.",
    },
    /** Household music server card. The link state only; no token is shown. */
    music: {
      heading: "biblioteca da casa",
      off: "A integração está desligada. Define FLO_SOULBEET_MCP_URL para ligar o Soulbeet.",
      endpoint: "servidor",
      scope: "permissões",
      expires: "renovação",
      connected: "ligado",
      disconnected: "desligado",
      needsAuth: "A ligação expirou. Liga outra vez para continuar a usar a biblioteca.",
      lastError: "último erro",
      state: "estado",
      connectedNotice: "Biblioteca da casa ligada.",
      errorNotice: "A autorização não foi concluída. Tenta outra vez.",
      connect: "ligar",
      connecting: "a ligar…",
      disconnect: "desligar",
      disconnecting: "a desligar…",
      refresh: "atualizar",
      opened:
        "Termina a autorização na janela que abriu. Depois toca em atualizar.",
      connectFailed: "Não foi possível iniciar a ligação.",
      disconnectFailed: "Não foi possível desligar a biblioteca.",
    },
  },

  tool: {
    resultAria: "Resultado da ferramenta: {tool}",
    incomplete: "A ferramenta não concluiu.",
    done: "Concluído.",
    imageAlt: "{tool}: resultado em imagem",
    less: "[ menos ]",
    more: "[ mais ]",
  },

  errors: {
    requestFailed: "O pedido falhou ({status})",
    invalidChatResponse: "Resposta inválida do serviço de conversa.",
    invalidTelemetryResponse: "Resposta inválida do serviço de telemetria.",
    invalidSettingsResponse: "Resposta inválida do serviço de definições.",
    invalidToolResponse: "Resposta inválida do serviço de ferramentas.",
    toolFailed: "A ferramenta falhou.",
    notConfigured:
      "A voz em direto não está configurada. Pede ao operador da casa para adicionar a chave da API Gemini.",
    timeout: "A Flo demorou demasiado a responder.",
    unreachable: "Não foi possível contactar a Flo.",
    historyLoad: "Não foi possível carregar o histórico guardado.",
    micRequired:
      "O acesso ao microfone é necessário para o modo de voz em direto.",
    cancelled: "Cancelado. Nada foi alterado.",
    cancelledBeforeApproval:
      "A ação foi cancelada antes de precisar de aprovação.",
    toolFinished: "{tool} concluído.",
    interrupted: "Ligação de voz interrompida.",
    liveStart: "Não foi possível iniciar a sessão de voz em direto.",
    liveConnect: "Não foi possível ligar ao servidor de voz em direto.",
    tooManySuffix: "Espera um momento e tenta de novo.",
    tooMany: "Demasiadas tentativas. Espera um minuto e tenta de novo.",
    invalidPin: "O PIN não corresponde. Tenta de novo.",
    sessionEnded: "A tua sessão terminou. Inicia sessão de novo.",
    deviceMismatch:
      "Este dispositivo já não está autorizado. Inicia sessão de novo.",
    guestHistory:
      "As sessões de convidado não podem abrir o histórico guardado.",
    requestIncomplete: "A Flo não conseguiu concluir o pedido.",
    signInRead:
      "A Flo não conseguiu ler a resposta de início de sessão. Tenta de novo.",
  },
});

/**
 * Fill `{name}` placeholders. Unknown keys are left intact so a typo is
 * visible instead of silently printing `undefined`.
 */
export function fmt(
  template: string,
  values: Record<string, string | number>
): string {
  return template.replace(/\{(\w+)\}/g, (match, key: string) =>
    key in values ? String(values[key]) : match
  );
}
