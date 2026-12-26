package kernel

func ReturnLabel(stage string) string {
	switch stage {
	case "review":
		return "на проверке"
	case "clarify":
		return "нужно уточнение"
	case "approved":
		return "одобрена"
	case "waiting":
		return "ожидается товар"
	case "received":
		return "товар принят"
	case "paid":
		return "возврат денег подтверждён"
	case "closed":
		return "закрыта"
	case "rejected":
		return "отказано"
	case "cancelled":
		return "отменена"
	default:
		return "зарегистрирована"
	}
}
