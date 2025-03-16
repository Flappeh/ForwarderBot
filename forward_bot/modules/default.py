from telegram import Update
from telegram.ext import ContextTypes, CommandHandler, filters
from telegram.constants import ParseMode
from functools import wraps
from forward_bot import bot
from time import sleep
from forward_bot.environment import env
import sys


PM_START_TEXT = """
Halo {}, I'm {}!

Untuk dapat memulai proses forward, mulai dengan melakukan /help !
"""

PM_HELP_TEXT = """
<b>Tele Forwarder Bot</b>

Command yang dapat dilakukan:

- /start -> Mulai bot

- /help -> Show message ini

- /add_source -> Tambah channel sebagai *sumber* message

- /add_dest -> Tambah channel sebagai *tujuan* message

- /login &lt;password&gt; -> Login ke bot dengan password.
"""

def restricted(func):
    """Decorator to check if user is allowed."""
    @wraps(func)
    async def wrapper(update: Update, context):
        owner_id = env.get_owner()  # Always fetch latest users'
        user_id = update.effective_user.id
        if user_id != owner_id:
            await update.message.reply_text("You are not authorized to use this bot.")
            return
        return await func(update, context)
    return wrapper

@restricted
async def start(update: Update, context: ContextTypes.DEFAULT_TYPE):
    chat = update.effective_chat
    message = update.effective_message
    user = update.effective_user
    
    if not (chat and message and user):
        return
    if chat.type == "private":
        await message.reply_text(
            PM_START_TEXT.format(user.first_name, context.bot.first_name),
            parse_mode=ParseMode.HTML,
        )
    else:
        msg = await message.reply_text("Bot berjalan normal, mohon message di private chat untuk melakukan setup!")
        sleep(1)
        await context.bot.delete_message(msg.chat_id, msg.id)
        await context.bot.delete_message(msg.chat_id, message.id)

@restricted
async def help(update: Update, context: ContextTypes.DEFAULT_TYPE):
    chat = update.effective_chat
    message = update.effective_message
    
    if not (chat and message):
        return

    if not chat.type == "private":
        msg = await message.reply_text("Contact me via PM to get a list of usable commands.")
        sleep(1)
        await context.bot.delete_message(msg.chat_id, msg.id)
        await context.bot.delete_message(msg.chat_id, message.id)
    else:
        await message.reply_text(PM_HELP_TEXT, parse_mode=ParseMode.HTML)

async def handle_error(update: Update, context: ContextTypes.DEFAULT_TYPE):
    print(f"Update {update} caused error : {context.error}")
    context.application.updater.stop()
    context.application.stop()
    context.application.shutdown()
    sys.exit()

bot.add_handler(CommandHandler("start", start))
bot.add_handler(CommandHandler("help", help))
bot.add_error_handler(handle_error)
