from telegram import Update
from telegram.ext import ContextTypes, CommandHandler, filters
from telegram.constants import ParseMode

from forward_bot import bot
from forward_bot.environment import env 
from time import sleep


SUCCESS_LOGIN = """
Halo {}, anda berhasil login!
"""

FAILED_LOGIN = """
Password yang di input salah!
"""


async def login(update: Update, context: ContextTypes.DEFAULT_TYPE):
    chat = update.effective_chat
    message = update.effective_message
    user = update.effective_user
    args = context.args[0]
    if not (chat and message and user):
        return

    if chat.type == "private":
        if args == env.BOT_PASSWORD:
            env.set_owner_id(user.id)
            msg = await message.reply_text(
                SUCCESS_LOGIN.format(user.first_name),
                parse_mode=ParseMode.HTML,
            )
        else:
            msg = await message.reply_text(
                FAILED_LOGIN.format(user.first_name),
                parse_mode=ParseMode.HTML,
            )
    else:
        msg = await message.reply_text("Mohon login lewat private message!")
        
    sleep(1)
    await context.bot.delete_message(msg.chat_id, msg.id)
    await context.bot.delete_message(msg.chat_id, message.id)

bot.add_handler(CommandHandler("login", login))
