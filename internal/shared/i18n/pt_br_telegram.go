package i18n

var portugueseBrazilianTelegram = map[string]string{
	"tg.start":             "Você está conectado a %[1]s. Me pergunte o que você perguntaria no app web — tenho a mesma memória, os mesmos objetivos e os mesmos registros.\n\nMande /help para ver o que eu consigo fazer.",
	"tg.help":              "Me pergunte o que você perguntaria no app web — como está indo um objetivo, como foi a sua semana, se você deve treinar hoje.\n\nEsta é a mesma conversa do chat da web. Pergunte aqui, e a resposta está lá também.\n\nAntes de escrever qualquer coisa — um registro, um objetivo — eu mostro o que vou fazer e espero um sim.\n\n/help — esta mensagem\n/stats — como as coisas estão indo (acrescente week, month ou year)\n/unlink — desconectar este chat da sua conta",
	"tg.notlinked":         "Este chat não está conectado a nenhuma conta Rumosol.",
	"tg.stats.unavailable": "Ainda não consigo ler seus números neste servidor. Eles estão todos no aplicativo web.",
	"tg.stats.failed":      "Não consegui ler seus números agora. Tente de novo daqui a pouco.",
	"tg.stats.empty":       "Ainda não há nada registrado nesse período.",
	"tg.unlinked":          "Desconectado. Nada do que você disse é apagado — a conversa inteira continua no app web. Para conectar de novo, pegue um código novo em Configurações → Conexões de agentes.",

	"tg.onboard":     "Termine de configurar sua conta no app web do Rumosol primeiro, e depois fale comigo de novo.",
	"tg.linked":      "Conectado a %[1]s. Fale comigo quando quiser — tenho a mesma memória e os mesmos objetivos do app web.",
	"tg.takenlink":   "Este chat já está conectado a outra conta Rumosol.",
	"tg.toomany":     "Tentativas demais. Espere um minuto e tente seu código de novo.",
	"tg.photofailed": "Não deu para salvar essa foto.",

	// Documents: what the bot reads, and what it says when it cannot.
	"tg.file.refused":     "Consigo ler arquivos PDF, Word (.docx), Excel (.xlsx), CSV, TSV, de texto, Markdown e JSON de até %[1]d MB. Envie um desses.",
	"tg.file.unavailable": "Ainda não consigo salvar arquivos neste servidor. Anexe pelo app do Rumosol.",
	"tg.file.failed":      "Não deu para salvar esse arquivo. Pode enviar de novo?",

	"tg.voice.unavailable": "Ainda não consigo ouvir áudios neste servidor. Escreve aí que eu respondo do mesmo jeito.",
	"tg.voice.toolong":     "Esse áudio é mais longo do que eu consigo ouvir. Tenta um mais curto, ou escreve.",
	"tg.voice.toobig":      "Essa gravação é maior do que eu consigo processar. Tenta uma mais curta.",
	"tg.voice.failed":      "Não consegui entender esse áudio. Tenta de novo, ou escreve.",
	"tg.voice.silent":      "Não ouvi nada aí. Tenta de novo?",
	"tg.voice.download":    "Não consegui baixar esse áudio. Manda de novo?",
	"tg.wrong":             "Deu alguma coisa errada do meu lado. Tente de novo daqui a pouco.",
	"tg.nocredit":          "Não consigo chegar a um modelo agora — o serviço está sem crédito. Tente de novo daqui a pouco.",
	"tg.aiconsent":         "Seu coach está desligado até você permitir o compartilhamento de dados com a IA. Você pode ligá-lo no app Rumosol, em Ajustes.",
	"ai.consent.off":       "A IA está desligada na sua conta. Ative em Ajustes, em Compartilhamento de dados com a IA.",

	"tg.confirm.again": "Ainda preciso de um sim ou de um não primeiro.",
	"tg.confirm":       "Antes de fazer isso, você confirma?",
	"tg.confirm.yes":   "Sim, pode fazer",
	"tg.confirm.no":    "Não",

	"tg.quota.minute": "Você chegou no seu limite de mensagens com o treinador. Tente de novo em menos de um minuto.",
	"tg.quota.hour":   "Você chegou no seu limite de mensagens com o treinador. Tente de novo daqui a mais ou menos uma hora.",
	"tg.quota.n":      "Você chegou no seu limite de mensagens com o treinador. Tente de novo daqui a %[1]d minutos.",

	"tg.digest.empty": "%[2]s: ainda não há nada registrado.",
}
