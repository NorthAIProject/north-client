package i18n

var portugueseEuropeanTelegram = map[string]string{
	"tg.start":             "Estás ligado a %[1]s. Pergunta-me o que perguntarias na app web — tenho a mesma memória, os mesmos objetivos e os mesmos registos.\n\nEnvia /help para veres o que consigo fazer.",
	"tg.help":              "Pergunta-me o que perguntarias na app web — como vai um objetivo, como foi a tua semana, se deves treinar hoje.\n\nEsta é a mesma conversa do chat da web. Pergunta aqui, e a resposta também está lá.\n\nAntes de escrever seja o que for — um registo, um objetivo — mostro-te o que vou fazer e espero por um sim.\n\n/help — esta mensagem\n/stats — como as coisas estão a correr (acrescenta week, month ou year)\n/unlink — desligar este chat da tua conta",
	"tg.notlinked":         "Este chat não está ligado a nenhuma conta Rumosol.",
	"tg.stats.unavailable": "Ainda não consigo ler os teus números neste servidor. Estão todos na aplicação web.",
	"tg.stats.failed":      "Não consegui ler os teus números agora. Tenta outra vez daqui a pouco.",
	"tg.stats.empty":       "Ainda não há nada registado nesse período.",
	"tg.unlinked":          "Desligado. Nada do que disseste é apagado — a conversa inteira continua na app web. Para voltares a ligar, pede um código novo em Definições → Ligações de agentes.",

	"tg.onboard":     "Acaba primeiro de configurar a tua conta na app web do Rumosol, e depois fala comigo outra vez.",
	"tg.linked":      "Ligado a %[1]s. Fala comigo quando quiseres — tenho a mesma memória e os mesmos objetivos que a app web.",
	"tg.takenlink":   "Este chat já está ligado a outra conta Rumosol.",
	"tg.toomany":     "Demasiadas tentativas. Espera um minuto e tenta o teu código outra vez.",
	"tg.photofailed": "Não foi possível guardar essa foto.",

	// Documents: what the bot reads, and what it says when it cannot.
	"tg.file.refused":     "Consigo ler ficheiros PDF, Word (.docx), Excel (.xlsx), CSV, TSV, de texto, Markdown e JSON até %[1]d MB. Envia um desses.",
	"tg.file.unavailable": "Ainda não consigo guardar ficheiros neste servidor. Anexa-o na app Rumosol.",
	"tg.file.failed":      "Não foi possível guardar esse ficheiro. Podes enviá-lo outra vez?",

	"tg.voice.unavailable": "Ainda não consigo ouvir mensagens de voz neste servidor. Escreve e eu respondo na mesma.",
	"tg.voice.toolong":     "Essa mensagem de voz é mais longa do que consigo ouvir. Tenta uma mais curta, ou escreve.",
	"tg.voice.toobig":      "Essa gravação é maior do que consigo processar. Tenta uma mais curta.",
	"tg.voice.failed":      "Não consegui perceber essa mensagem de voz. Tenta outra vez, ou escreve.",
	"tg.voice.silent":      "Não ouvi nada aí. Tentas outra vez?",
	"tg.voice.download":    "Não consegui descarregar essa mensagem de voz. Envias outra vez?",
	"tg.wrong":             "Correu alguma coisa mal do meu lado. Tenta outra vez daqui a pouco.",
	"tg.nocredit":          "Não consigo chegar a um modelo agora — o serviço está sem crédito. Tenta outra vez daqui a pouco.",
	"tg.aiconsent":         "O teu coach está desligado até permitires a partilha de dados com a IA. Podes ligá-lo na app Rumosol, em Definições.",
	"ai.consent.off":       "A IA está desligada na tua conta. Liga-a em Definições, em Partilha de dados com a IA.",

	"tg.confirm.again": "Ainda preciso de um sim ou de um não primeiro.",
	"tg.confirm":       "Antes de fazer isto, confirmas?",
	"tg.confirm.yes":   "Sim, faz",
	"tg.confirm.no":    "Não",

	"tg.quota.minute": "Chegaste ao teu limite de mensagens com o treinador. Tenta outra vez daqui a menos de um minuto.",
	"tg.quota.hour":   "Chegaste ao teu limite de mensagens com o treinador. Tenta outra vez daqui a cerca de uma hora.",
	"tg.quota.n":      "Chegaste ao teu limite de mensagens com o treinador. Tenta outra vez daqui a %[1]d minutos.",

	"tg.digest.empty": "%[2]s: ainda não há nada registado.",
}
