from bot.telegram import TelegramMessage


class MessageProcessor:
    @staticmethod
    def process_message(message: TelegramMessage, command_args: str | None) -> str | None:
        quote_text = message.quote_text
        reply_text = message.reply_to_message.text if message.reply_to_message else None
        text = command_args or quote_text or reply_text
        return text.strip() if text else None
